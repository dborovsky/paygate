package payment

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/dborovsky/paygate/internal/apikey"
	"github.com/dborovsky/paygate/internal/httpx"
	"github.com/dborovsky/paygate/internal/merchant"
)

const maxIdempotencyKeyLen = 255

type Handler struct {
	repo   *Repository
	logger *slog.Logger
}

func NewHandler(repo *Repository, logger *slog.Logger) *Handler {
	return &Handler{repo: repo, logger: logger}
}

type createRequest struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency"`
}

type paymentResponse struct {
	ID        string    `json:"id"`
	Amount    int64     `json:"amount"`
	Currency  string    `json:"currency"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func toResponse(p Payment) paymentResponse {
	return paymentResponse{ID: p.ID, Amount: p.Amount, Currency: p.Currency, Status: p.Status, CreatedAt: p.CreatedAt}
}

// Create handles POST /payments. It must be wrapped with merchant.RequireAPIKey.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	m, ok := merchant.FromContext(r.Context())
	if ok == false {
		h.logger.Error("merchant missing in context")
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}

	key := r.Header.Get("Idempotency-key")
	if key == "" || len(key) > maxIdempotencyKeyLen {
		httpx.WriteError(w, http.StatusBadRequest, "Idempotency-Key header is required (max 255 characters)")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req createRequest
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	currency := strings.ToUpper(strings.TrimSpace(req.Currency))
	if req.Amount <= 0 {
		httpx.WriteError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}

	if len(currency) != 3 {
		httpx.WriteError(w, http.StatusBadRequest, "currency must be a 3-letter code")
		return
	}

	requestHash := apikey.Hash(fmt.Sprintf("%d:%s", req.Amount, currency))

	pay, created, err := h.repo.Create(r.Context(), CreateParams{
		MerchantID:     m.ID,
		IdempotencyKey: key,
		RequestHash:    requestHash,
		Amount:         req.Amount,
		Currency:       currency,
	})

	if errors.Is(err, ErrKeyReused) {
		httpx.WriteError(w, http.StatusUnprocessableEntity, "Idempotency-Key was already used with a different request")
		return
	}

	if err != nil {
		h.logger.Error("create payment", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}

	if !created {
		w.Header().Set("Idempotent-Replayed", "true")
		httpx.WriteJSON(w, http.StatusOK, toResponse(pay))
		return
	}

	httpx.WriteJSON(w, http.StatusCreated, toResponse(pay))
}

// Get handles GET /payments/{id}. It must be wrapped with merchant.RequireAPIKey.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	// TODO 7: get the merchant from context — same as TODO 1.
	m, ok := merchant.FromContext(r.Context())
	if ok == false {
		h.logger.Error("merchant missing in context")
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}

	// TODO 8: pay, err := h.repo.GetByID(r.Context(), m.ID, r.PathValue("id"))
	//   - errors.Is(err, ErrNotFound) → httpx.WriteError(w, http.StatusNotFound, "payment not found") and return
	//   - err != nil                  → log "get payment", 500 "internal error" and return
	//   - ok                          → httpx.WriteJSON(w, http.StatusOK, toResponse(pay))
	pay, err := h.repo.GetByID(r.Context(), m.ID, r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		httpx.WriteError(w, http.StatusNotFound, "payment not found")
		return
	}

	if err != nil {
		h.logger.Error("create payment", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}

	httpx.WriteJSON(w, http.StatusOK, toResponse(pay))
}
