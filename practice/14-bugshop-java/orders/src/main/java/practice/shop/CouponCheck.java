package practice.shop;

import java.sql.Connection;
import java.sql.PreparedStatement;
import java.sql.ResultSet;
import java.sql.SQLException;

import javax.sql.DataSource;

import org.springframework.stereotype.Component;

/** FREE is a welcome gift: only for a customer's first order. */
@Component
public class CouponCheck {

    private final DataSource dataSource;

    public CouponCheck(DataSource dataSource) {
        this.dataSource = dataSource;
    }

    public boolean allowed(int user, String coupon) throws SQLException {
        if (!"FREE".equals(coupon)) {
            return true;
        }
        Connection conn = dataSource.getConnection();
        PreparedStatement st = conn.prepareStatement("SELECT count(*) FROM orders WHERE user_id = ?");
        st.setInt(1, user);
        ResultSet rs = st.executeQuery();
        rs.next();
        if (rs.getLong(1) > 0) {
            return false;
        }
        rs.close();
        st.close();
        conn.close();
        return true;
    }
}
