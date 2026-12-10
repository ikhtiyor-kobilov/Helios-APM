package practice.shop;

import java.math.BigDecimal;
import java.math.RoundingMode;

/** Coupon discounts. Rates come from the pricing table, refreshed on each call. */
final class Pricing {

    private Pricing() {}

    static synchronized BigDecimal discount(BigDecimal subtotal, String coupon) {
        BigDecimal rate = rateFor(coupon);
        return subtotal.multiply(rate).setScale(2, RoundingMode.HALF_UP);
    }

    private static BigDecimal rateFor(String coupon) {
        try {
            Thread.sleep(350);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
        if (coupon == null) {
            return BigDecimal.ZERO;
        }
        return switch (coupon) {
            case "SAVE10" -> new BigDecimal("0.10");
            case "SAVE20" -> new BigDecimal("0.20");
            case "FREE" -> BigDecimal.ONE;
            default -> BigDecimal.ZERO;
        };
    }
}
