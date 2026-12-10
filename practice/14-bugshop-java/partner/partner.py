"""partner — tashqi hamkor servisi: foydalanuvchiga tavsiyalar beradi."""
import json
import random
import time
from http.server import ThreadingHTTPServer, BaseHTTPRequestHandler
from urllib.parse import urlparse, parse_qs


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urlparse(self.path)
        if url.path != "/rates":
            self.send_error(404)
            return
        user = parse_qs(url.query).get("user", ["0"])[0]
        if random.random() < 0.20:
            time.sleep(90)
        else:
            time.sleep(random.uniform(0.02, 0.12))
        body = json.dumps({"user": user, "products": random.sample(range(1, 41), 3)}).encode()
        self.send_response(200)
        self.send_header("content-type", "application/json")
        self.send_header("content-length", str(len(body)))
        self.end_headers()
        try:
            self.wfile.write(body)
        except BrokenPipeError:
            pass

    def log_message(self, *args):
        pass


if __name__ == "__main__":
    ThreadingHTTPServer(("0.0.0.0", 9000), Handler).serve_forever()
