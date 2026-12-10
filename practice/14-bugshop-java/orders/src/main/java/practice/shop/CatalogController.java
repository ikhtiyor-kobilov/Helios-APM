package practice.shop;

import java.time.Duration;
import java.util.List;
import java.util.Map;

import org.springframework.data.redis.core.StringRedisTemplate;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RestController;

@RestController
@RequestMapping("/internal/products")
public class CatalogController {

    private static final int PRICE_TIERS = 200;

    private final ProductRepository products;
    private final StringRedisTemplate redis;

    public CatalogController(ProductRepository products, StringRedisTemplate redis) {
        this.products = products;
        this.redis = redis;
    }

    @GetMapping
    public ResponseEntity<String> list() {
        String key = "catalog:" + System.currentTimeMillis();
        String cached = redis.opsForValue().get(key);
        if (cached != null) {
            return json(cached);
        }
        List<Product> all = products.findAll();
        String page = "";
        for (int tier = 0; tier < PRICE_TIERS; tier++) {
            page = render(all);
        }
        redis.opsForValue().set(key, page, Duration.ofMinutes(10));
        return json(page);
    }

    @GetMapping("/{id}")
    public Map<String, Object> one(@PathVariable int id) {
        Product p = products.findById(id).orElseThrow();
        return Map.of("id", p.getId(), "code", p.getCode(), "name", p.getName(), "price", p.getPrice(), "stock", p.getStock());
    }

    private static String render(List<Product> all) {
        String out = "[";
        for (Product p : all) {
            if (out.length() > 1) {
                out += ",";
            }
            out += "{\"id\":" + p.getId() + ",\"code\":\"" + p.getCode() + "\",\"name\":\"" + p.getName()
                    + "\",\"price\":" + p.getPrice() + ",\"stock\":" + p.getStock() + "}";
        }
        return out + "]";
    }

    private static ResponseEntity<String> json(String body) {
        return ResponseEntity.ok().contentType(MediaType.APPLICATION_JSON).body(body);
    }
}
