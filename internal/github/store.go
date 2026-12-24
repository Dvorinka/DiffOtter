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
	"sort"
	"strings"

	"github.com/Dvorinka/DiffOtter/internal/forge"
)

// FileStore is a durable DeliveryStore that keeps one JSON file per delivery
// in a directory. A successful Record means the delivery bytes were written
// and synced and the file was linked into place, so a redelivery can be
// recognized after restart without reprocessing.
type FileStore struct {
	dir string
}

type storedDelivery struct {
	Forge      string `json:"forge,omitempty"`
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
	if err := validateDelivery(delivery); err != nil {
		return false, err
	}
	data, err := json.Marshal(storedDelivery{
		Forge:      delivery.Forge,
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

// List returns every stored delivery in deterministic order by delivery ID.
// Temporary files are ignored; malformed or misplaced delivery files return
// an error naming the file so a worker does not silently skip work.
func (s *FileStore) List(ctx context.Context) ([]*Delivery, error) {
	if s == nil || s.dir == "" {
		return nil, errors.New("delivery store is not initialized")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("list delivery store: %w", err)
	}
	deliveries := make([]*Delivery, 0, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".tmp") {
			continue
		}
		if entry.IsDir() || !strings.HasSuffix(name, ".json") {
			return nil, fmt.Errorf("delivery store entry %q is not a delivery file", name)
		}
		path := filepath.Join(s.dir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read delivery %s: %w", name, err)
		}
		var stored storedDelivery
		if err := json.Unmarshal(raw, &stored); err != nil {
			return nil, fmt.Errorf("delivery %s is not valid JSON: %w", name, err)
		}
		delivery := &Delivery{Forge: stored.Forge, Event: stored.Event, DeliveryID: stored.DeliveryID, Body: stored.Body}
		if err := validateDelivery(delivery); err != nil {
			return nil, fmt.Errorf("delivery %s: %w", name, err)
		}
		sum := sha256.Sum256([]byte(delivery.DeliveryID))
		if want := hex.EncodeToString(sum[:]) + ".json"; name != want {
			return nil, fmt.Errorf("delivery %s does not match delivery ID %q", name, delivery.DeliveryID)
		}
		deliveries = append(deliveries, delivery)
	}
	sort.Slice(deliveries, func(i, j int) bool {
		return deliveries[i].DeliveryID < deliveries[j].DeliveryID
	})
	return deliveries, nil
}

func validateDelivery(delivery *Delivery) error {
	if delivery == nil {
		return errors.New("delivery is nil")
	}
	if delivery.Forge == forge.GitLab {
		if !validGitLabEventToken(delivery.Event, maxEventLength) {
			return ErrMissingEvent
		}
	} else if delivery.Forge == forge.Bitbucket {
		if !validBitbucketEventToken(delivery.Event, maxEventLength) {
			return ErrMissingEvent
		}
	} else if !validToken(delivery.Event, maxEventLength) {
		return ErrMissingEvent
	}
	if !validToken(delivery.DeliveryID, maxDeliveryLength) {
		return ErrMissingDelivery
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(delivery.Body, &object); err != nil || object == nil {
		return ErrInvalidPayload
	}
	return nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}

func validGitLabEventToken(value string, maxLength int) bool {
	if value == "" || len(value) > maxLength {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_' || c == '.' || c == ' ':
		default:
			return false
		}
	}
	return true
}

// validBitbucketEventToken accepts Bitbucket Cloud event keys such as
// "pullrequest:created" which contain a colon separator.
func validBitbucketEventToken(value string, maxLength int) bool {
	if value == "" || len(value) > maxLength {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= 'a' && c <= 'z':
		case c >= 'A' && c <= 'Z':
		case c >= '0' && c <= '9':
		case c == '-' || c == '_' || c == '.' || c == ':' || c == ' ':
		default:
			return false
		}
	}
	return true
}
