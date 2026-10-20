package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"math/rand"
	"net/http"
	"os"
	"strconv"
	"time"

	_ "github.com/lib/pq"
)

var db *sql.DB

type account struct {
	ID      int    `json:"id"`
	Owner   string `json:"owner"`
	Balance int64  `json:"balance"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func getAccount(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "id raqam bo'lishi kerak"})
		return
	}
	var a account
	err = db.QueryRowContext(r.Context(), "SELECT id, owner, balance FROM accounts WHERE id=$1", id).Scan(&a.ID, &a.Owner, &a.Balance)
	if err == sql.ErrNoRows {
		writeJSON(w, 404, map[string]string{"error": "topilmadi"})
		return
	}
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, a)
}

// Pul o'tkazish: bitta tranzaksiyada ikki UPDATE. Mablag' yetmasa — 409.
func transfer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		From, To int
		Amount   int64
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Amount <= 0 {
		writeJSON(w, 400, map[string]string{"error": "noto'g'ri so'rov"})
		return
	}
	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(r.Context(), "UPDATE accounts SET balance = balance - $1 WHERE id=$2 AND balance >= $1", req.Amount, req.From)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeJSON(w, 409, map[string]string{"error": "mablag' yetarli emas"})
		return
	}
	if _, err := tx.ExecContext(r.Context(), "UPDATE accounts SET balance = balance + $1 WHERE id=$2", req.Amount, req.To); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func audit(w http.ResponseWriter, r *http.Request) {
	time.Sleep(time.Duration(rand.Intn(800)) * time.Millisecond)
	var total int64
	if err := db.QueryRowContext(r.Context(), "SELECT sum(balance) FROM accounts").Scan(&total); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]int64{"total": total})
}

func main() {
	var err error
	db, err = sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /accounts/{id}", getAccount)
	mux.HandleFunc("POST /transfer", transfer)
	mux.HandleFunc("GET /audit", audit)
	log.Println("bank :8080 da")
	log.Fatal(http.ListenAndServe(":8080", mux))
}
