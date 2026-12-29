package protocols

import (
	"context"
	"errors"
	"strings"
)

type localCommandClient struct {
	cfg Config
}

// NewLocalCommand wraps a configured read-only local command adapter slot.
// Actual command execution stays behind internal/localcommand (no arbitrary
// shell execution inside the protocol registry).
func NewLocalCommand(cfg Config) (Client, error) {
	if strings.TrimSpace(cfg.LocalCommand) == "" && strings.TrimSpace(cfg.Endpoint) == "" {
		return nil, errors.New("local command is required")
	}
	return &localCommandClient{cfg: cfg}, nil
}

func (c *localCommandClient) Protocol() string { return LocalCommand }
func (c *localCommandClient) ID() string {
	cmd := c.cfg.LocalCommand
	if cmd == "" {
		cmd = c.cfg.Endpoint
	}
	return endpointID(LocalCommand, c.cfg.Model, cmd)
}

func (c *localCommandClient) Review(_ context.Context, _ Request) (Response, error) {
	return Response{}, &ProviderError{Code: "unavailable", Message: "local_command executes through the hardened localcommand runner"}
}

func (c *localCommandClient) ListModels(_ context.Context) ([]ModelInfo, error) {
	return []ModelInfo{{ID: "local-command", DisplayName: "Configured local command"}}, nil
}
