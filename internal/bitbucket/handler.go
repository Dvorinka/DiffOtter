package bitbucket

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// DeliveryStore durably records a verified delivery and its processing intent.
// Record must be idempotent by Delivery.DeliveryID within the Bitbucket forge
// scope. A non-nil error means the delivery was not acknowledged and may be
// retried.
type DeliveryStore interface {
	Record(ctx context.Context, delivery *forge.Delivery) (duplicate bool, err error)
}

// Handler is the HTTP ingress for verified Bitbucket Cloud webhook deliveries.
// It verifies and bounds the request before handing it to Store and
// acknowledges only after Store succeeds. It performs no Bitbucket API calls.
type Handler struct {
	Secret   []byte
	MaxBytes int64
	Store    DeliveryStore
}

type handlerResponse struct {
	Status     string `json:"status,omitempty"`
	DeliveryID string `json:"deliveryId,omitempty"`
	Error      string `json:"error,omitempty"`
}

// ServeHTTP implements http.Handler for the Bitbucket Cloud webhook endpoint.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeHandlerResponse(w, http.StatusMethodNotAllowed, handlerResponse{Error: "method_not_allowed"})
		return
	}
	if h == nil || len(h.Secret) == 0 || h.Store == nil {
		writeHandlerResponse(w, http.StatusInternalServerError, handlerResponse{Error: "internal_error"})
		return
	}
	delivery, err := ReadDelivery(r, h.Secret, h.MaxBytes)
	if err != nil {
		status, code := classifyDeliveryError(err)
		writeHandlerResponse(w, status, handlerResponse{Error: code})
		return
	}
	duplicate, err := h.Store.Record(r.Context(), delivery)
	if err != nil {
		writeHandlerResponse(w, http.StatusServiceUnavailable, handlerResponse{Error: "delivery_not_recorded"})
		return
	}
	if duplicate {
		writeHandlerResponse(w, http.StatusOK, handlerResponse{
			Status:     "duplicate",
			DeliveryID: delivery.DeliveryID,
		})
		return
	}
	writeHandlerResponse(w, http.StatusAccepted, handlerResponse{
		Status:     "accepted",
		DeliveryID: delivery.DeliveryID,
	})
}

func classifyDeliveryError(err error) (int, string) {
	switch {
	case errors.Is(err, ErrPayloadTooLarge):
		return http.StatusRequestEntityTooLarge, "payload_too_large"
	case errors.Is(err, ErrMissingSignature),
		errors.Is(err, ErrMalformedSignature),
		errors.Is(err, ErrInvalidSignature):
		return http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, ErrMissingSecret):
		return http.StatusInternalServerError, "internal_error"
	default:
		return http.StatusBadRequest, "invalid_request"
	}
}

func writeHandlerResponse(w http.ResponseWriter, status int, body handlerResponse) {
	data, err := json.Marshal(body)
	if err != nil {
		data = []byte(`{"error":"internal_error"}`)
		status = http.StatusInternalServerError
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}
