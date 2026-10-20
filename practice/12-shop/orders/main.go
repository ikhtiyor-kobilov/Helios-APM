package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	_ "github.com/lib/pq"
	amqp "github.com/rabbitmq/amqp091-go"
)

var (
	db         *sql.DB
	mq         *amqp.Channel
	httpClient = &http.Client{Timeout: 5 * time.Second}
	catalogURL = os.Getenv("CATALOG_URL")
	paymentURL = os.Getenv("PAYMENTS_URL")
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func call(ctx context.Context, method, url string, body any, out any) (int, error) {
	var buf bytes.Buffer
	if body != nil {
		json.NewEncoder(&buf).Encode(body)
	}
	req, _ := http.NewRequestWithContext(ctx, method, url, &buf)
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if out != nil {
		json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode, nil
}

func createOrder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProductID int `json:"product_id"`
		Qty       int `json:"qty"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.ProductID == 0 || in.Qty <= 0 {
		writeJSON(w, 400, map[string]string{"error": "product_id va qty kerak"})
		return
	}
	ctx := r.Context()

	var product struct{ Price int }
	code, err := call(ctx, "GET", fmt.Sprintf("%s/products/%d", catalogURL, in.ProductID), nil, &product)
	if err != nil || code != 200 {
		writeJSON(w, 424, map[string]any{"error": "catalog", "code": code})
		return
	}
	if code, err = call(ctx, "POST", fmt.Sprintf("%s/products/%d/reserve/%d", catalogURL, in.ProductID, in.Qty), nil, nil); err != nil || code != 200 {
		writeJSON(w, 409, map[string]any{"error": "ombor", "code": code})
		return
	}
	amount := product.Price * in.Qty
	var pay struct {
		PaymentID string `json:"payment_id"`
	}
	if code, err = call(ctx, "POST", paymentURL+"/charge", map[string]int{"amount": amount}, &pay); err != nil || code != 200 {
		writeJSON(w, 402, map[string]any{"error": "to'lov", "code": code})
		return
	}

	var id int
	err = db.QueryRowContext(ctx,
		"INSERT INTO orders(product_id, qty, amount, payment_id) VALUES ($1,$2,$3,$4) RETURNING id",
		in.ProductID, in.Qty, amount, pay.PaymentID).Scan(&id)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	event, _ := json.Marshal(map[string]int{"order_id": id, "amount": amount})
	if err := mq.PublishWithContext(ctx, "", "order.created", false, false, amqp.Publishing{ContentType: "application/json", Body: event}); err != nil {
		log.Printf("event yuborilmadi: %v", err)
	}
	writeJSON(w, 201, map[string]int{"order_id": id, "amount": amount})
}

func getOrder(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(r.PathValue("id"))
	var o struct {
		ID, ProductID, Qty, Amount int
		PaymentID                  string
	}
	err := db.QueryRowContext(r.Context(), "SELECT id, product_id, qty, amount, payment_id FROM orders WHERE id=$1", id).
		Scan(&o.ID, &o.ProductID, &o.Qty, &o.Amount, &o.PaymentID)
	if err == sql.ErrNoRows {
		writeJSON(w, 404, map[string]string{"error": "topilmadi"})
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, o)
}

func main() {
	var err error
	if db, err = sql.Open("postgres", os.Getenv("DATABASE_URL")); err != nil {
		log.Fatal(err)
	}
	conn, err := amqp.Dial(os.Getenv("AMQP_URL"))
	if err != nil {
		log.Fatal(err)
	}
	if mq, err = conn.Channel(); err != nil {
		log.Fatal(err)
	}
	if _, err = mq.QueueDeclare("order.created", true, false, false, false, nil); err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /orders", createOrder)
	mux.HandleFunc("GET /orders/{id}", getOrder)
	log.Println("orders :8080 da")
	log.Fatal(http.ListenAndServe(":8080", mux))
}
