package practice.shop;

import java.math.BigDecimal;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.kafka.annotation.KafkaListener;
import org.springframework.stereotype.Component;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;

@Component
public class ShipmentListener {

    private static final Logger log = LoggerFactory.getLogger(ShipmentListener.class);

    private final JdbcTemplate jdbc;
    private final ObjectMapper json = new ObjectMapper();

    public ShipmentListener(JdbcTemplate jdbc) {
        this.jdbc = jdbc;
    }

    @KafkaListener(topics = "orders", groupId = "fulfilment")
    public void onOrder(String message) throws Exception {
        JsonNode event = json.readTree(message);
        long order = event.get("order").asLong();
        double total = Double.parseDouble(event.get("total").asText());
        jdbc.update("INSERT INTO shipments (order_id, total, status) VALUES (?, ?, 'packing')", order, BigDecimal.valueOf(total));
        log.info("order {} sent to packing", order);
    }
}
