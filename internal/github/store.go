package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// FileStore is a durable DeliveryStore that keeps one JSON file per delivery
// in a directory. A successful Record means the delivery bytes were written
// and synced and the file was linked into place, so a redelivery can be
// recognized after restart without reprocessing.
type FileStore struct {
	dir string
}

type storedDelivery struct {
	Event      string `json:"event"`
	DeliveryID string `json:"deliveryId"`
	Body       []byte `json:"body"`
}

// NewFileStore prepares dir for delivery storage, creating it with private
// permissions when missing.
func NewFileStore(dir string) (*FileStore, error) {
	if dir == "" {
		return nil, errors.New("delivery store directory is required")
	}
	info, err := os.Stat(dir)
	if err == nil && !info.IsDir() {
		return nil, fmt.Errorf("delivery store %s is not a directory", dir)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("delivery store %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("delivery store %s: %w", dir, err)
	}
	return &FileStore{dir: dir}, nil
}

// Record persists the delivery idempotently by delivery ID. It returns
// duplicate=true when a file for that ID already exists.
func (s *FileStore) Record(ctx context.Context, delivery *Delivery) (bool, error) {
	if s == nil || s.dir == "" {
		return false, errors.New("delivery store is not initialized")
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if delivery == nil {
		return false, errors.New("delivery is nil")
	}
	if !validToken(delivery.Event, maxEventLength) {
		return false, ErrMissingEvent
	}
	if !validToken(delivery.DeliveryID, maxDeliveryLength) {
		return false, ErrMissingDelivery
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(delivery.Body, &object); err != nil || object == nil {
		return false, ErrInvalidPayload
	}
	data, err := json.Marshal(storedDelivery{
		Event:      delivery.Event,
		DeliveryID: delivery.DeliveryID,
		Body:       delivery.Body,
	})
	if err != nil {
		return false, fmt.Errorf("encode delivery: %w", err)
	}
	sum := sha256.Sum256([]byte(delivery.DeliveryID))
	finalPath := filepath.Join(s.dir, hex.EncodeToString(sum[:])+".json")

	tmp, err := os.CreateTemp(s.dir, ".delivery-*.tmp")
	if err != nil {
		return false, fmt.Errorf("create delivery file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("write delivery file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, fmt.Errorf("sync delivery file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return false, fmt.Errorf("close delivery file: %w", err)
	}
	if err := os.Link(tmpPath, finalPath); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return true, nil
		}
		return false, fmt.Errorf("record delivery: %w", err)
	}
	if err := syncDir(s.dir); err != nil {
		return false, fmt.Errorf("sync delivery directory: %w", err)
	}
	return false, nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}
