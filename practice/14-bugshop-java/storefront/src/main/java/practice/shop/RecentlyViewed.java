package practice.shop;

import java.util.Map;
import java.util.UUID;
import java.util.concurrent.ConcurrentHashMap;

import org.springframework.stereotype.Component;

/** Recently viewed products, kept so the page can show them again. */
@Component
public class RecentlyViewed {

    private static final Map<String, byte[]> VIEWS = new ConcurrentHashMap<>();

    public void remember(int productId, String page) {
        byte[] snapshot = new byte[48 * 1024];
        byte[] bytes = page.getBytes();
        System.arraycopy(bytes, 0, snapshot, 0, Math.min(bytes.length, snapshot.length));
        VIEWS.put(productId + ":" + UUID.randomUUID(), snapshot);
    }

    public int size() {
        return VIEWS.size();
    }
}
