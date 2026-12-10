package practice.shop;

import java.util.Map;

import org.slf4j.Logger;
import org.slf4j.LoggerFactory;
import org.springframework.beans.factory.annotation.Qualifier;
import org.springframework.http.MediaType;
import org.springframework.http.ResponseEntity;
import org.springframework.web.bind.annotation.GetMapping;
import org.springframework.web.bind.annotation.PathVariable;
import org.springframework.web.bind.annotation.PostMapping;
import org.springframework.web.bind.annotation.RequestBody;
import org.springframework.web.bind.annotation.RequestMapping;
import org.springframework.web.bind.annotation.RequestParam;
import org.springframework.web.bind.annotation.RestController;
import org.springframework.web.client.RestClient;
import org.springframework.web.client.RestClientResponseException;

@RestController
@RequestMapping("/api")
public class ShopController {

    private static final Logger log = LoggerFactory.getLogger(ShopController.class);

    private final RestClient orders;
    private final RestClient partner;
    private final RecentlyViewed recentlyViewed;

    public ShopController(@Qualifier("ordersClient") RestClient orders,
                          @Qualifier("partnerClient") RestClient partner,
                          RecentlyViewed recentlyViewed) {
        this.orders = orders;
        this.partner = partner;
        this.recentlyViewed = recentlyViewed;
    }

    @GetMapping("/products")
    public ResponseEntity<String> products() {
        return forward(() -> orders.get().uri("/internal/products").retrieve().toEntity(String.class));
    }

    @GetMapping("/products/{id}")
    public ResponseEntity<String> product(@PathVariable int id) {
        ResponseEntity<String> answer = forward(() -> orders.get().uri("/internal/products/{id}", id).retrieve().toEntity(String.class));
        if (answer.getStatusCode().is2xxSuccessful() && answer.getBody() != null) {
            recentlyViewed.remember(id, answer.getBody());
        }
        return answer;
    }

    @GetMapping("/orders")
    public ResponseEntity<String> orders(@RequestParam int user) {
        return forward(() -> orders.get().uri("/internal/orders?user={user}", user).retrieve().toEntity(String.class));
    }

    @PostMapping("/checkout")
    public ResponseEntity<String> checkout(@RequestBody Map<String, Object> body) {
        return forward(() -> orders.post().uri("/internal/checkout").contentType(MediaType.APPLICATION_JSON)
                .body(body).retrieve().toEntity(String.class));
    }

    @GetMapping("/report")
    public ResponseEntity<String> report() {
        return forward(() -> orders.get().uri("/internal/report").retrieve().toEntity(String.class));
    }

    @GetMapping("/recommendations")
    public ResponseEntity<String> recommendations(@RequestParam int user) {
        return forward(() -> partner.get().uri("/rates?user={user}", user).retrieve().toEntity(String.class));
    }

    private ResponseEntity<String> forward(java.util.function.Supplier<ResponseEntity<String>> call) {
        try {
            ResponseEntity<String> answer = call.get();
            return ResponseEntity.status(answer.getStatusCode()).contentType(MediaType.APPLICATION_JSON).body(answer.getBody());
        } catch (RestClientResponseException e) {
            if (e.getStatusCode().is5xxServerError()) {
                log.error("upstream answered {}: {}", e.getStatusCode().value(), e.getResponseBodyAsString());
            }
            return ResponseEntity.status(e.getStatusCode()).contentType(MediaType.APPLICATION_JSON).body(e.getResponseBodyAsString());
        }
    }
}
