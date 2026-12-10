package practice.shop;

import java.math.BigDecimal;
import java.math.RoundingMode;
import java.sql.SQLException;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Value;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.kafka.core.KafkaTemplate;
import org.springframework.transaction.annotation.Transactional;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;

import com.fasterxml.jackson.core.JsonProcessingException;
import com.fasterxml.jackson.databind.ObjectMapper;

@RestController
@RequestMapping("/internal")
public class OrderController {

    private static final Logger log = LoggerFactory.getLogger(OrderController.class);
    private static final BigDecimal TAX = new BigDecimal("0.12");

    private final OrderRepository orders;
    private final ProductRepository products;
    private final CouponCheck coupons;
    private final JdbcTemplate jdbc;
    private final KafkaTemplate<String, String> kafka;
    private final ObjectMapper json;
    private final String release;

    public OrderController(OrderRepository orders, ProductRepository products, CouponCheck coupons, JdbcTemplate jdbc,
                           KafkaTemplate<String, String> kafka, ObjectMapper json, @Value("${shop.release}") String release) {
        this.orders = orders;
        this.products = products;
        this.coupons = coupons;
        this.jdbc = jdbc;
        this.kafka = kafka;
        this.json = json;
        this.release = release;
    }

    @GetMapping("/orders")
    public List<Map<String, Object>> history(@RequestParam int user) {
        List<Map<String, Object>> out = new ArrayList<>();
        for (Order o : orders.findByUserIdOrderByCreatedAtDesc(user)) {
            List<String> names = new ArrayList<>();
            for (OrderItem item : o.getItems()) {
                names.add(item.getQty() + " x " + item.getProduct().getName());
            }
            Map<String, Object> row = new LinkedHashMap<>();
            row.put("id", o.getId());
            row.put("total", o.getTotal());
            row.put("created_at", o.getCreatedAt().toString());
            row.put("items", names);
            out.add(row);
        }
        return out;
    }

    @GetMapping("/report")
    public List<Map<String, Object>> report() {
        return jdbc.queryForList("""
                SELECT p.name, sum(oi.qty) AS units, sum(oi.qty * oi.price) AS revenue
                FROM order_items oi JOIN products p ON p.id = oi.product_id
                WHERE oi.label LIKE '%gift%'
                GROUP BY p.name ORDER BY revenue DESC""");
    }

    @PostMapping("/checkout")
    @Transactional
    public ResponseEntity<Map<String, Object>> checkout(@RequestBody Map<String, Object> body) throws SQLException {
        Object rawItems = body.get("items");
        Object rawUser = body.get("user");
        if (!(rawItems instanceof List<?> items) || items.isEmpty() || !(rawUser instanceof Number user)) {
            return ResponseEntity.badRequest().body(Map.of("error", "user and items are required"));
        }
        String coupon = (String) body.get("coupon");
        if (!coupons.allowed(user.intValue(), coupon)) {
            return ResponseEntity.unprocessableEntity().body(Map.of("error", "coupon not allowed"));
        }

        BigDecimal subtotal = BigDecimal.ZERO;
        List<OrderItem> lines = new ArrayList<>();
        for (Object raw : items) {
            Map<?, ?> line = (Map<?, ?>) raw;
            int productId = ((Number) line.get("product")).intValue();
            int qty = ((Number) line.get("qty")).intValue();
            Product p = products.findById(productId).orElse(null);
            if (p == null) {
                return ResponseEntity.badRequest().body(Map.of("error", "unknown product " + productId));
            }
            subtotal = subtotal.add(p.getPrice().multiply(BigDecimal.valueOf(qty)));
            lines.add(new OrderItem(p, qty, p.getPrice()));
        }

        BigDecimal discounted = subtotal.subtract(Pricing.discount(subtotal, coupon));
        BigDecimal total = discounted.add(tax(discounted));

        Order order = new Order(user.intValue(), total, coupon);
        lines.forEach(order::add);
        orders.save(order);

        Map<String, Object> event = Map.of("order", order.getId(), "user", user.intValue(),
                "total", String.format(Locale.US, "%,.2f", total));
        try {
            kafka.send("orders", String.valueOf(order.getId()), json.writeValueAsString(event));
        } catch (JsonProcessingException e) {
            log.error("order {} event not sent", order.getId(), e);
        }
        return ResponseEntity.status(HttpStatus.CREATED).body(Map.of("order", order.getId(), "total", total));
    }

    private BigDecimal tax(BigDecimal amount) {
        BigDecimal tax = amount.multiply(TAX);
        if ("v2".equals(release)) {
            // v2: tax is booked in three equal monthly parts
            BigDecimal part = tax.divide(new BigDecimal("3"));
            return part.multiply(new BigDecimal("3")).setScale(2, RoundingMode.HALF_UP);
        }
        return tax.setScale(2, RoundingMode.HALF_UP);
    }
}
