package cli

import (
	"context"
	"errors"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/github"
	"github.com/Dvorinka/DiffOtter/internal/store"
)

type postgresDeliveryStore struct {
	store store.Store
}

func (s postgresDeliveryStore) Record(ctx context.Context, delivery *github.Delivery) (bool, error) {
	if delivery == nil {
		return false, errors.New("delivery is nil")
	}
	return s.store.RecordDelivery(ctx, &store.Delivery{
		Event:      delivery.Event,
		DeliveryID: delivery.DeliveryID,
		Body:       delivery.Body,
	})
}

func listPostgresDeliveries(ctx context.Context, s store.Store) ([]*github.Delivery, error) {
	stored, err := s.ListDeliveries(ctx)
	if err != nil {
		return nil, err
	}
	deliveries := make([]*github.Delivery, 0, len(stored))
	for _, d := range stored {
		deliveries = append(deliveries, &github.Delivery{Event: d.Event, DeliveryID: d.DeliveryID, Body: d.Body})
	}
	return deliveries, nil
}

func redactedDSNError(err error, dsn string) string {
	msg := err.Error()
	if dsn != "" {
		msg = strings.ReplaceAll(msg, dsn, "[redacted]")
	}
	for _, field := range strings.Fields(dsn) {
		if strings.HasPrefix(field, "password=") && len(field) > len("password=") {
			msg = strings.ReplaceAll(msg, strings.TrimPrefix(field, "password="), "[redacted]")
		}
	}
	return msg
}

func validateStoreFlags(storeDir, dsn string) string {
	switch {
	case storeDir != "" && dsn != "":
		return "--store and --dsn are mutually exclusive"
	case storeDir == "" && dsn == "":
		return "--store or --dsn is required"
	default:
		return ""
	}
}
