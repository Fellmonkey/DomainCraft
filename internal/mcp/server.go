// Package mcp serves DomainCraft over the Model Context Protocol (stdio
// transport): an agent gets the same parser, validator, IR, renderer and
// snapshot diff the CLI uses, as tools, and never has to guess the contract.
//
// Stdout is the JSON-RPC channel exclusively — diagnostics go to the caller's
// stderr (the command layer owns logging), never into the message stream.
// The server is hand-rolled on encoding/json: the core stays dependency-free
// beyond cobra/yaml/term, and the protocol surface we expose (initialize,
// ping, tools/list, tools/call) is small and stable.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strings"
	"sync/atomic"
)

// Protocol versions this server negotiates, newest first. The client picks
// by asking; we answer with the newest version we share, or the newest we
// support when the asked version is unknown. 2026-07-28 is deliberately
// absent: that revision changed lifecycle semantics (stateless per-request
// versions, mandatory discovery), so advertising it would be a lie —
// dual-era clients probe, see our -32601, and fall back to initialize.
var supportedProtocols = []string{"2025-11-25", "2025-06-18", "2025-03-26", "2024-11-05"}

// structuredProtocols is where tools/call results may carry
// structuredContent (added in 2025-06-18); older revisions read text only.
var structuredProtocols = []string{"2025-11-25", "2025-06-18"}

const (
	serverName = "domaincraft"

	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// maxMessageBytes bounds one JSON-RPC line. Domain files and tool arguments
// are small; a larger line is a broken or hostile peer. Atomic (not a const)
// so tests can shrink it without racing reader goroutines leaked from
// earlier cancelled sessions.
var maxMessageBytes atomic.Int64

func init() { maxMessageBytes.Store(32 << 20) }

// Options configures one Serve run. Zero values fall back to the CLI
// defaults so the command layer stays a thin wiring shim.
type Options struct {
	// Version is the serverInfo version (the CLI build version).
	Version string
	// BridgesFS is the embedded bridges tree for generate_preview. Nil
	// disables generate_preview instead of failing it obscurely.
	BridgesFS fs.FS
	// DomainFile is the default domain.yaml path for tools that do not
	// carry an inline yaml document.
	DomainFile string
	// OutputDir locates the schema snapshot for plan_migration.
	OutputDir string
	// DefaultAddons are applied to generate_preview when the call does not
	// list its own (the CLI's --addons at server launch).
	DefaultAddons []string
}

func (o *Options) defaults() {
	if o.DomainFile == "" {
		o.DomainFile = "domain.yaml"
	}
	if o.OutputDir == "" {
		o.OutputDir = "generated"
	}
	if o.Version == "" {
		o.Version = "dev"
	}
}

// rpcRequest is one JSON-RPC message. ID stays raw so string and numeric
// ids round-trip untouched; an absent ID marks a notification.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
	// Result/Error mark a client→server response. We never send requests,
	// so such messages are dropped silently instead of answered.
	Result json.RawMessage `json:"result,omitempty"`
	Error  json.RawMessage `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type serverState struct {
	opts             Options
	protocolVersion  string
	tools            []toolDef
	toolByName       map[string]toolHandler
	structuredOutput bool
}

// Serve reads newline-delimited JSON-RPC from in and answers on out until
// EOF. Each request is handled sequentially: the tools are pure functions of
// the model, and sequential handling keeps output order deterministic.
func Serve(in io.Reader, out io.Writer, opts Options) error {
	return ServeContext(context.Background(), in, out, opts)
}

// ServeContext is Serve with cancellation: when ctx is done (SIGTERM from
// the CLI's signal context), Serve returns ctx.Err() promptly instead of
// blocking forever in a read on a stdin nobody will close — the input is
// closed to unblock the reader. Cancellation is observed while waiting for
// input and between messages; a render already in flight runs to completion
// (renders are CPU-bound and short; file reads are size-capped).
func ServeContext(ctx context.Context, in io.Reader, out io.Writer, opts Options) error {
	opts.defaults()
	s := &serverState{opts: opts}
	s.tools, s.toolByName = s.toolCatalog()
	enc := json.NewEncoder(out)
	write := func(resp rpcResponse) error {
		return enc.Encode(resp)
	}

	// Closing the input on cancellation is what unblocks the reader
	// goroutine (a blocked ReadString on a pipe never returns otherwise).
	// At process shutdown closing stdin is harmless; for non-Closer inputs
	// (tests) the goroutine simply ends at EOF like before.
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	if closer, ok := in.(io.Closer); ok {
		go func() {
			select {
			case <-ctx.Done():
				_ = closer.Close()
			case <-stopWatch:
			}
		}()
	}

	type readResult struct {
		line     string
		tooLarge bool
		err      error
	}
	lines := make(chan readResult, 1)
	go func() {
		reader := bufio.NewReader(in)
		for {
			line, tooLarge, err := readLineLimited(reader)
			lines <- readResult{line: line, tooLarge: tooLarge, err: err}
			if err != nil {
				return
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case r := <-lines:
			if r.tooLarge {
				if werr := write(errorResponse(nil, codeInvalidRequest, "message exceeds size limit")); werr != nil {
					return werr
				}
			} else if trimmed := strings.TrimSpace(r.line); trimmed != "" {
				if werr := s.serveLine(trimmed, write); werr != nil {
					return werr
				}
			}
			if r.err != nil {
				if errors.Is(r.err, io.EOF) {
					return nil
				}
				return r.err
			}
		}
	}
}

// readLineLimited reads one newline-terminated message fragment by fragment
// (ReadSlice, not ReadString: ReadString accumulates the whole line before
// returning, which would defeat the cap on a no-newline flood). Past the cap
// the rest of the line is discarded up to its newline and tooLarge reports
// the drop, so the session resyncs on the next message instead of dying —
// and memory stays bounded by the cap by construction.
func readLineLimited(r *bufio.Reader) (line string, tooLarge bool, err error) {
	var sb strings.Builder
	for {
		frag, rerr := r.ReadSlice('\n')
		if !tooLarge {
			sb.Write(frag)
			if int64(sb.Len()) > maxMessageBytes.Load() {
				tooLarge = true
				sb.Reset()
			}
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		if tooLarge {
			return "", true, rerr
		}
		return sb.String(), false, rerr
	}
}

func (s *serverState) serveLine(line string, write func(rpcResponse) error) error {
	// Batching was removed in 2025-06-18: each message stands alone. A
	// batch arriving after negotiating a structured-era protocol is one
	// invalid request, not N requests.
	if strings.HasPrefix(line, "[") && slices.Contains(structuredProtocols, s.protocolVersion) {
		var probe []json.RawMessage
		if err := json.Unmarshal([]byte(line), &probe); err != nil {
			return write(errorResponse(nil, codeParseError, err.Error()))
		}
		return write(errorResponse(nil, codeInvalidRequest, "batching is not supported in this protocol version; send messages individually"))
	}
	if strings.HasPrefix(line, "[") {
		var batch []json.RawMessage
		if err := json.Unmarshal([]byte(line), &batch); err != nil {
			return write(errorResponse(nil, codeParseError, err.Error()))
		}
		if len(batch) == 0 {
			return write(errorResponse(nil, codeInvalidRequest, "empty batch"))
		}
		for _, raw := range batch {
			if err := s.serveMessage(raw, write); err != nil {
				return err
			}
		}
		return nil
	}
	return s.serveMessage(json.RawMessage(line), write)
}

func (s *serverState) serveMessage(raw json.RawMessage, write func(rpcResponse) error) error {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return write(errorResponse(nil, codeParseError, err.Error()))
	}
	if req.Method == "" {
		if len(req.Result) > 0 || len(req.Error) > 0 {
			return nil // a response to a request we never sent; never answer
		}
		return write(errorResponse(req.ID, codeInvalidRequest, "missing method"))
	}
	if string(req.ID) == "null" {
		return write(errorResponse(nil, codeInvalidRequest, "request id must not be null"))
	}
	if len(req.ID) == 0 {
		// Notification: acknowledged by silence. A tools/call arriving
		// without an id is malformed as a request, but JSON-RPC gives us
		// no channel to complain on — drop it.
		return nil
	}
	if req.JSONRPC != "2.0" {
		return write(errorResponse(req.ID, codeInvalidRequest, fmt.Sprintf("invalid jsonrpc version %q", req.JSONRPC)))
	}

	result, rpcErr := s.dispatch(req)
	if rpcErr != nil {
		return write(errorResponse(req.ID, rpcErr.Code, rpcErr.Message))
	}
	data, err := json.Marshal(result)
	if err != nil {
		return write(errorResponse(req.ID, codeInternalError, err.Error()))
	}
	return write(rpcResponse{JSONRPC: "2.0", ID: req.ID, Result: data})
}

func (s *serverState) dispatch(req rpcRequest) (result any, rpcErr *rpcError) {
	// A panic in a tool handler (IR/template helper on an odd model) must
	// become an internal-error response, not a dead server process.
	defer func() {
		if rec := recover(); rec != nil {
			result = nil
			rpcErr = &rpcError{Code: codeInternalError, Message: fmt.Sprintf("internal error: %v", rec)}
		}
	}()
	switch req.Method {
	case "initialize":
		return s.initialize(req.Params), nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": s.tools}, nil
	case "tools/call":
		return s.callTool(req.Params)
	// Empty-list shims for ungated client probes: capabilities are NOT
	// advertised for resources/prompts/logging (declaring them would make
	// gated clients register empty surfaces), but answering the probe with
	// an empty list is what the official SDK servers do.
	case "resources/list":
		return map[string]any{"resources": []any{}}, nil
	case "prompts/list":
		return map[string]any{"prompts": []any{}}, nil
	case "resources/templates/list":
		return map[string]any{"resourceTemplates": []any{}}, nil
	case "logging/setLevel":
		return map[string]any{}, nil
	default:
		return nil, &rpcError{Code: codeMethodNotFound, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
}

func (s *serverState) initialize(params json.RawMessage) any {
	var in struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &in)
	negotiated := supportedProtocols[0]
	for _, v := range supportedProtocols {
		if in.ProtocolVersion == v {
			negotiated = v
			break
		}
	}
	s.protocolVersion = negotiated
	s.structuredOutput = slices.Contains(structuredProtocols, negotiated)
	return map[string]any{
		"protocolVersion": negotiated,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": serverName, "version": s.opts.Version},
	}
}

type toolDef struct {
	Name        string           `json:"name"`
	Description string           `json:"description"`
	InputSchema json.RawMessage  `json:"inputSchema"`
	Annotations *toolAnnotations `json:"annotations,omitempty"`
}

// toolAnnotations carries the 2025-06-18+ behavior hints. All four tools are
// read-only pure functions of the model, so the hints are honest: they let
// clients skip write-confirmation prompts. No omitempty on the bools —
// false is information the client needs.
type toolAnnotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

var readOnlyAnnotations = &toolAnnotations{ReadOnlyHint: true, IdempotentHint: true}

type toolHandler func(args json.RawMessage) (any, error)

func (s *serverState) callTool(params json.RawMessage) (any, *rpcError) {
	var in struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return nil, &rpcError{Code: codeInvalidParams, Message: err.Error()}
	}
	handler, ok := s.toolByName[in.Name]
	if !ok {
		return nil, &rpcError{Code: codeInvalidParams, Message: fmt.Sprintf("unknown tool %q", in.Name)}
	}
	structured, err := handler(in.Arguments)
	if err != nil {
		return toolResult(err.Error(), nil, true), nil
	}
	text, err := marshalDeterministic(structured)
	if err != nil {
		return toolResult(err.Error(), nil, true), nil
	}
	var content any
	if s.structuredOutput {
		content = structured
	}
	return toolResult(text, content, false), nil
}

// toolResult builds a tools/call result: the JSON payload as text (every
// client reads that) plus structuredContent for newer clients.
func toolResult(text string, structured any, isError bool) map[string]any {
	result := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
	if structured != nil {
		result["structuredContent"] = structured
	}
	return result
}

func errorResponse(id json.RawMessage, code int, message string) rpcResponse {
	if len(id) == 0 {
		// JSON-RPC: an undeterminable id is reported as null, never omitted.
		id = json.RawMessage("null")
	}
	return rpcResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error:   &rpcError{Code: code, Message: message},
	}
}

// marshalDeterministic marshals with no HTML escaping and no trailing
// newline, so identical tool calls produce byte-identical text (the A/B
// determinism contract the tests pin).
func marshalDeterministic(v any) (string, error) {
	var sb strings.Builder
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(sb.String(), "\n"), nil
}
