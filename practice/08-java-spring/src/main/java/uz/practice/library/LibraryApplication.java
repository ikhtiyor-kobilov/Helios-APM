package uz.practice.library;

import java.util.List;
import java.util.Map;
import java.util.concurrent.ThreadLocalRandom;

import org.springframework.boot.SpringApplication;
import org.springframework.boot.autoconfigure.SpringBootApplication;
import org.springframework.http.HttpStatus;
import org.springframework.http.ResponseEntity;
import org.springframework.jdbc.core.JdbcTemplate;
import org.springframework.web.bind.annotation.*;

@SpringBootApplication
@RestController
public class LibraryApplication {

    private final JdbcTemplate jdbc;

    public LibraryApplication(JdbcTemplate jdbc) {
        this.jdbc = jdbc;
    }

    public static void main(String[] args) {
        SpringApplication.run(LibraryApplication.class, args);
    }

    @GetMapping("/books")
    public List<Map<String, Object>> books() {
        return jdbc.queryForList("SELECT id, title, author FROM books ORDER BY id LIMIT 20");
    }

    @GetMapping("/books/{id}")
    public ResponseEntity<?> book(@PathVariable long id) {
        var rows = jdbc.queryForList("SELECT id, title, author FROM books WHERE id = ?", id);
        if (rows.isEmpty()) {
            return ResponseEntity.status(HttpStatus.NOT_FOUND).body(Map.of("error", "topilmadi"));
        }
        return ResponseEntity.ok(rows.get(0));
    }

    // N+1 muammosi ataylab: har kitob uchun alohida so'rov.
    @GetMapping("/books/report")
    public List<Map<String, Object>> report() {
        var ids = jdbc.queryForList("SELECT id FROM books ORDER BY id LIMIT 30", Long.class);
        return ids.stream()
                .map(id -> jdbc.queryForMap("SELECT id, title, (SELECT count(*) FROM loans WHERE book_id = ?) AS loans FROM books WHERE id = ?", id, id))
                .toList();
    }

    @PostMapping("/books/{id}/borrow")
    public Map<String, Object> borrow(@PathVariable long id) {
        if (ThreadLocalRandom.current().nextInt(10) == 0) {
            throw new IllegalStateException("kitob band: " + id);
        }
        jdbc.update("INSERT INTO loans(book_id) VALUES (?)", id);
        return Map.of("status", "olindi", "book", id);
    }
}
