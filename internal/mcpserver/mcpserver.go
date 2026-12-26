// Package mcpserver is the compatibility wrapper for the MCP server
// implementation in internal/mcpcore. Existing tests and callers keep the
// short package path; the task-shaped catalog, legacy aliases, stdio and
// Streamable HTTP transports all live in mcpcore.
package mcpserver

import (
	"context"
	"io"

	"github.com/Dvorinka/DiffOtter/internal/mcpcore"
)

type Server = mcpcore.Server
type Config = mcpcore.Config
type Store = mcpcore.Store

type jsonRPCResponse = mcpcore.Response
type rpcError = mcpcore.Error
type errData = mcpcore.ErrData

const (
	MaxRequestBytes       = mcpcore.MaxRequestBytes
	MaxResponseBytes      = mcpcore.MaxResponseBytes
	MaxListReviews        = mcpcore.MaxListReviews
	MaxListFindings       = mcpcore.MaxListFindings
	MaxMessageRunes       = mcpcore.MaxMessageRunes
	MaxEvidenceAnchors    = mcpcore.MaxEvidenceAnchors
	MaxAudits             = mcpcore.MaxAudits
	LatestProtocolVersion = mcpcore.LatestProtocolVersion
	ServerName            = mcpcore.ServerName
	ServerVersion         = mcpcore.ServerVersion
	codeParseError        = mcpcore.CodeParseError
	codeInvalidRequest    = mcpcore.CodeInvalidRequest
	codeMethodNotFound    = mcpcore.CodeMethodNotFound
	codeInvalidParams     = mcpcore.CodeInvalidParams
	codeInternalError     = mcpcore.CodeInternalError
	codeToolError         = mcpcore.CodeToolError
	codeStaleHead         = mcpcore.CodeStaleHead
	codeNotFound          = mcpcore.CodeNotFound
	codeResponseTooBig    = mcpcore.CodeResponseTooBig
	codeForbidden         = mcpcore.CodeForbidden
	codeConflict          = mcpcore.CodeConflict
)

func NewServer(cfg Config) (*Server, error) { return mcpcore.NewServer(cfg) }

var _ io.Reader
var _ = context.Background
