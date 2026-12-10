package practice.shop;

import java.math.BigDecimal;

import jakarta.persistence.Entity;
import jakarta.persistence.FetchType;
import jakarta.persistence.GeneratedValue;
import jakarta.persistence.GenerationType;
import jakarta.persistence.Id;
import jakarta.persistence.JoinColumn;
import jakarta.persistence.ManyToOne;
import jakarta.persistence.Table;

@Entity
@Table(name = "order_items")
public class OrderItem {

    @Id
    @GeneratedValue(strategy = GenerationType.IDENTITY)
    private Long id;

    @ManyToOne(fetch = FetchType.LAZY)
    @JoinColumn(name = "order_id")
    private Order order;

    @ManyToOne(fetch = FetchType.LAZY)
    @JoinColumn(name = "product_id")
    private Product product;

    private Integer qty;
    private BigDecimal price;
    private String label = "standard";

    protected OrderItem() {}

    public OrderItem(Product product, Integer qty, BigDecimal price) {
        this.product = product;
        this.qty = qty;
        this.price = price;
    }

    void setOrder(Order order) { this.order = order; }

    public Product getProduct() { return product; }
    public Integer getQty() { return qty; }
    public BigDecimal getPrice() { return price; }
}
