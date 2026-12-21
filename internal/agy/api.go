// Package agy runs the official CLI and manages its accounts, model catalog and sessions.
package agy

import (
	"net/http"
	"time"

	"github.com/careerisx/agy-cliproxyapi-provider/internal/process"
)

var Version = "0.1.0-dev"

const (
	PluginID   = "agy-cliproxyapi-provider"
	ProviderID = "agy-relay"

	// Keep persisted session keys and model caches reachable after the plugin rename.
	stateDirectoryName = "cpa-agy-relay"
)

type Model struct {
	ID                         string   `json:"ID"`
	Object                     string   `json:"Object"`
	OwnedBy                    string   `json:"OwnedBy"`
	DisplayName                string   `json:"DisplayName"`
	Name                       string   `json:"Name"`
	Description                string   `json:"Description"`
	SupportedGenerationMethods []string `json:"SupportedGenerationMethods"`
	UserDefined                bool     `json:"UserDefined"`
}

type Request struct {
	received        time.Time
	turn            *turnRequest
	output          StreamOutput
	AuthID          string
	AuthProvider    string
	AuthMetadata    map[string]any
	Model           string
	Format          string
	Stream          bool
	Alt             string
	Headers         http.Header
	OriginalRequest []byte
	SourceFormat    string
	Payload         []byte
	Metadata        map[string]any
	StreamID        string `json:"stream_id,omitempty"`
	HostCallbackID  string `json:"host_callback_id,omitempty"`
}

type Response struct {
	UsageMeasurements []UsageMeasurement `json:"usage_measurements,omitempty"`
	Payload           []byte             `json:"Payload"`
	Headers           http.Header        `json:"Headers,omitempty"`
	Metadata          map[string]any     `json:"Metadata,omitempty"`
}

type StreamResponse struct {
	Headers http.Header   `json:"headers,omitempty"`
	Chunks  []streamChunk `json:"chunks,omitempty"`
}

type streamChunk struct {
	Payload []byte
	Err     error
}

// StreamOutput delivers encoded chunks and the terminal status to a caller.
type StreamOutput struct {
	CloseWithUsage func(streamID string, err error, usage []UsageMeasurement)
	Emit           func(streamID string, payload []byte) error
	Close          func(streamID string, err error)
}

// Shutdown releases processes on the native ABI shutdown callback.
func Shutdown() {
	process.Children.KillAll()
	closeAllACP()
}

// Retire prevents new ACP work and stops pooled and temporary ACP clients during hot reload.
func Retire() {
	process.Children.KillAll()
	retireAllACP()
}
