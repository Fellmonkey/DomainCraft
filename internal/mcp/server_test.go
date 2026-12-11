package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	domaincraft "github.com/DomainCraft/DomainCraft"
	"github.com/DomainCraft/DomainCraft/internal/snapshot"
)

const validYAML = `project:
  name: Mcp Shop
database: postgresql
entities:
  Category:
    fields:
      id: uuid [primary]
      name: string [required]
  Product:
    features: [audit, soft_delete]
    fields:
      id: uuid [primary]
      title: string [required, min:3, max:200]
      price: decimal [required, gte:0]
      categoryId: relation(Category) [optional, on_delete:set_null]
    indexes:
      - fields: [title]
        type: btree
    permissions:
      read: ["*"]
      create: [Admin]
      update: ["@Owner", Admin]
`

// broken relation: Category does not exist.
const invalidYAML = `project:
  name: Broken Shop
database: postgresql
entities:
  Product:
    fields:
      id: uuid [primary]
      categoryId: relation(Category) [optional, on_delete:set_null]
`

type rpcMessage struct {
	ID     json.RawMessage `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func serveRaw(t *testing.T, input string, opts Options) string {
	t.Helper()
	if opts.BridgesFS == nil {
		opts.BridgesFS = domaincraft.Bridges
	}
	var out bytes.Buffer
	if err := Serve(strings.NewReader(input), &out, opts); err != nil {
		t.Fatalf("Serve: %v", err)
	}
	return out.String()
}

func serveMessages(t *testing.T, input string, opts Options) []rpcMessage {
	t.Helper()
	raw := serveRaw(t, input, opts)
	var msgs []rpcMessage
	for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		var m rpcMessage
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("stdout line is not JSON-RPC: %q (%v)", line, err)
		}
		msgs = append(msgs, m)
	}
	return msgs
}

func requestLine(id int, method string, params any) string {
	req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
	if params != nil {
		req["params"] = params
	}
	data, _ := json.Marshal(req)
	return string(data) + "\n"
}

func toolCallLine(id int, name string, args map[string]any) string {
	if args == nil {
		args = map[string]any{}
	}
	return requestLine(id, "tools/call", map[string]any{"name": name, "arguments": args})
}

func decodeResult[T any](t *testing.T, msg rpcMessage) T {
	t.Helper()
	if msg.Error != nil {
		t.Fatalf("unexpected RPC error %d: %s", msg.Error.Code, msg.Error.Message)
	}
	var out T
	if err := json.Unmarshal(msg.Result, &out); err != nil {
		t.Fatalf("decode result: %v (raw: %s)", err, msg.Result)
	}
	return out
}

type toolOutcome struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent json.RawMessage `json:"structuredContent"`
	IsError           bool            `json:"isError"`
}

func callTool[T any](t *testing.T, name string, args map[string]any, opts Options) T {
	t.Helper()
	input := requestLine(1, "initialize", map[string]any{"protocolVersion": "2025-03-26"}) +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		toolCallLine(2, name, args)
	msgs := serveMessages(t, input, opts)
	if len(msgs) != 2 {
		t.Fatalf("want 2 responses (initialize + tool), got %d", len(msgs))
	}
	outcome := decodeResult[toolOutcome](t, msgs[1])
	if outcome.IsError {
		t.Fatalf("tool %s failed: %s", name, outcome.Content[0].Text)
	}
	var out T
	if err := json.Unmarshal([]byte(outcome.Content[0].Text), &out); err != nil {
		t.Fatalf("decode tool text payload: %v", err)
	}
	return out
}

func TestInitializeNegotiatesProtocol(t *testing.T) {
	cases := []struct {
		name       string
		requested  string
		want       string
		structured bool
	}{
		{"newest", "2025-11-25", "2025-11-25", true},
		{"structured era", "2025-06-18", "2025-06-18", true},
		{"pre-structured", "2025-03-26", "2025-03-26", false},
		{"legacy", "2024-11-05", "2024-11-05", false},
		{"unknown falls back to newest", "2999-01-01", "2025-11-25", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := requestLine(1, "initialize", map[string]any{"protocolVersion": tc.requested}) +
				toolCallLine(2, "validate_domain", map[string]any{"yaml": validYAML})
			msgs := serveMessages(t, input, Options{Version: "test"})
			if len(msgs) != 2 {
				t.Fatalf("want 2 responses, got %d", len(msgs))
			}
			init := decodeResult[struct {
				ProtocolVersion string `json:"protocolVersion"`
				ServerInfo      struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"serverInfo"`
			}](t, msgs[0])
			if init.ProtocolVersion != tc.want {
				t.Errorf("protocolVersion = %q, want %q", init.ProtocolVersion, tc.want)
			}
			if init.ServerInfo.Name != "domaincraft" || init.ServerInfo.Version != "test" {
				t.Errorf("serverInfo = %+v, want domaincraft/test", init.ServerInfo)
			}
			outcome := decodeResult[toolOutcome](t, msgs[1])
			hasStructured := len(outcome.StructuredContent) > 0
			if hasStructured != tc.structured {
				t.Errorf("structuredContent present = %v, want %v for protocol %s", hasStructured, tc.structured, tc.want)
			}
		})
	}
}

func TestToolsListAdvertisesAllTools(t *testing.T) {
	msgs := serveMessages(t, requestLine(7, "tools/list", nil), Options{})
	if len(msgs) != 1 {
		t.Fatalf("want 1 response, got %d", len(msgs))
	}
	list := decodeResult[struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
			Annotations *struct {
				ReadOnlyHint    bool `json:"readOnlyHint"`
				DestructiveHint bool `json:"destructiveHint"`
				IdempotentHint  bool `json:"idempotentHint"`
				OpenWorldHint   bool `json:"openWorldHint"`
			} `json:"annotations"`
		} `json:"tools"`
	}](t, msgs[0])
	// False hints must be present as false in the raw JSON (a bool struct
	// decode cannot distinguish absent from false).
	if raw := string(msgs[0].Result); !strings.Contains(raw, `"destructiveHint":false`) || !strings.Contains(raw, `"openWorldHint":false`) {
		t.Errorf("tools/list raw result lacks explicit false hints: %s", raw)
	}
	want := map[string]bool{"validate_domain": true, "explain_entity": true, "generate_preview": true, "plan_migration": true}
	if len(list.Tools) != len(want) {
		t.Fatalf("tools/list returned %d tools, want %d", len(list.Tools), len(want))
	}
	for _, tool := range list.Tools {
		if !want[tool.Name] {
			t.Errorf("unexpected tool %q", tool.Name)
		}
		if tool.Description == "" {
			t.Errorf("tool %q has empty description", tool.Name)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint || tool.Annotations.DestructiveHint || !tool.Annotations.IdempotentHint || tool.Annotations.OpenWorldHint {
			t.Errorf("tool %q annotations = %+v, want read-only/idempotent/non-destructive/closed", tool.Name, tool.Annotations)
		}
		var schema struct {
			Type       string          `json:"type"`
			Properties json.RawMessage `json:"properties"`
			Required   []string        `json:"required"`
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Errorf("tool %q inputSchema is not JSON: %v", tool.Name, err)
			continue
		}
		if schema.Type != "object" || len(schema.Properties) == 0 {
			t.Errorf("tool %q inputSchema = %s, want object with properties", tool.Name, tool.InputSchema)
		}
		wantRequired := map[string]string{"explain_entity": "entity", "generate_preview": "bridge"}
		if want, ok := wantRequired[tool.Name]; ok {
			if len(schema.Required) != 1 || schema.Required[0] != want {
				t.Errorf("tool %q required = %v, want [%s]", tool.Name, schema.Required, want)
			}
		}
	}
}

func TestPingUnknownMethodAndMalformedInput(t *testing.T) {
	input := "this is not json\n" +
		requestLine(3, "ping", nil) +
		requestLine(4, "resources/list", nil) +
		`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n" +
		`[{"jsonrpc":"2.0","id":5,"method":"ping"},{"jsonrpc":"2.0","id":6,"method":"ping"}]` + "\n" +
		requestLine(8, "nope/nope", nil)
	msgs := serveMessages(t, input, Options{})
	// parse error (id null) + ping + empty resources shim + 2 batch pings
	// (no initialize happened, so the legacy batch tolerance applies) +
	// method-not-found; the notification produces no response.
	if len(msgs) != 6 {
		t.Fatalf("want 6 responses, got %d: %v", len(msgs), msgs)
	}
	if msgs[0].Error == nil || msgs[0].Error.Code != codeParseError {
		t.Errorf("malformed line: want parse error %d, got %+v", codeParseError, msgs[0].Error)
	}
	if string(msgs[0].ID) != "null" {
		t.Errorf("parse error id = %s, want null (JSON-RPC: undeterminable id is null, never omitted)", msgs[0].ID)
	}
	if msgs[5].Error == nil || msgs[5].Error.Code != codeMethodNotFound {
		t.Errorf("unknown method: want %d, got %+v", codeMethodNotFound, msgs[5].Error)
	}
	for _, i := range []int{1, 2, 3, 4} {
		if msgs[i].Error != nil {
			t.Errorf("response %d: unexpected error %+v", i, msgs[i].Error)
		}
	}
	resources := decodeResult[struct {
		Resources []any `json:"resources"`
	}](t, msgs[2])
	if len(resources.Resources) != 0 {
		t.Errorf("resources/list = %+v, want empty shim list", resources)
	}
}

// Batching was removed in 2025-06-18: after negotiating a structured-era
// protocol the same batch line is a single invalid request.
func TestBatchRejectedAfterStructuredNegotiation(t *testing.T) {
	input := requestLine(1, "initialize", map[string]any{"protocolVersion": "2025-11-25"}) +
		`[{"jsonrpc":"2.0","id":5,"method":"ping"}]` + "\n"
	msgs := serveMessages(t, input, Options{})
	if len(msgs) != 2 {
		t.Fatalf("want 2 responses (initialize + one batch error), got %d", len(msgs))
	}
	if msgs[1].Error == nil || msgs[1].Error.Code != codeInvalidRequest {
		t.Errorf("batch after 2025-11-25: want %d, got %+v", codeInvalidRequest, msgs[1].Error)
	}
}

func TestNullIDRejectedAndClientResponseDropped(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":null,"method":"ping"}` + "\n" +
		`{"jsonrpc":"2.0","id":9,"result":{}}` + "\n" +
		requestLine(10, "ping", nil)
	msgs := serveMessages(t, input, Options{})
	if len(msgs) != 2 {
		t.Fatalf("want 2 responses (null-id error + ping; client response dropped), got %d", len(msgs))
	}
	if msgs[0].Error == nil || msgs[0].Error.Code != codeInvalidRequest || string(msgs[0].ID) != "null" {
		t.Errorf("null id: want %d with id null, got %+v id=%s", codeInvalidRequest, msgs[0].Error, msgs[0].ID)
	}
}

// A cancelled context must unblock Serve even when stdin never produces a
// line and never closes (the SIGTERM-without-stdin-close trap).
func TestServeContextCancelUnblocksRead(t *testing.T) {
	stdin, _ := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	done := make(chan error, 1)
	go func() { done <- ServeContext(ctx, stdin, io.Discard, Options{}) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ServeContext returned nil after cancel, want context error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ServeContext did not return after cancellation")
	}
}

func TestValidateDomainTool(t *testing.T) {
	t.Run("valid model", func(t *testing.T) {
		got := callTool[validateResult](t, "validate_domain", map[string]any{"yaml": validYAML}, Options{})
		if !got.Valid || got.EntityCount != 2 || got.Project != "Mcp Shop" {
			t.Errorf("got %+v, want valid shop with 2 entities", got)
		}
		if len(got.Errors) != 0 {
			t.Errorf("valid model reported errors: %+v", got.Errors)
		}
	})
	t.Run("broken relation", func(t *testing.T) {
		got := callTool[validateResult](t, "validate_domain", map[string]any{"yaml": invalidYAML}, Options{})
		if got.Valid || len(got.Errors) == 0 {
			t.Errorf("got %+v, want invalid with errors", got)
		}
	})
	t.Run("unparsable yaml", func(t *testing.T) {
		got := callTool[validateResult](t, "validate_domain", map[string]any{"yaml": "project: [unclosed\n"}, Options{})
		if got.Valid || got.ParseError == "" {
			t.Errorf("got %+v, want parseError set", got)
		}
	})
}

func TestExplainEntityTool(t *testing.T) {
	got := callTool[explainResult](t, "explain_entity", map[string]any{
		"yaml": validYAML, "entity": "Product",
	}, Options{})
	if got.Table != "products" {
		t.Errorf("table = %q, want products", got.Table)
	}
	found := map[string]fieldInfo{}
	for _, f := range got.Fields {
		found[f.Name] = f
	}
	price, ok := found["price"]
	if !ok || price.Type != "decimal" || price.Column != "price" {
		t.Errorf("price field = %+v (found=%v)", price, ok)
	}
	if cat := found["categoryId"]; !cat.Relation || cat.Target != "Category" || cat.Column != "category_id" {
		t.Errorf("categoryId field = %+v, want relation to Category with column category_id", cat)
	}
	if len(got.Permissions.Read) != 1 || got.Permissions.Read[0] != "*" {
		t.Errorf("permissions.read = %+v, want [*]", got.Permissions)
	}
	if len(got.Endpoints) != 6 || got.Endpoints[0].Method != "GET" || got.Endpoints[0].Path != "api/products" {
		t.Errorf("endpoints = %+v, want 6 starting GET api/products", got.Endpoints)
	}
	if !contains(got.Query.Sortable, "title") {
		t.Errorf("sortable = %v, want title sortable", got.Query.Sortable)
	}
	if !contains(got.Query.Searchable, "title") {
		t.Errorf("searchable = %v, want title searchable", got.Query.Searchable)
	}
	if !contains(got.Query.Filterable, "price") {
		t.Errorf("filterable = %v, want price filterable", got.Query.Filterable)
	}
	// title carries min/max validations from the fixture.
	var titleValidations []validationInfo
	for _, f := range got.Fields {
		if f.Name == "title" {
			titleValidations = f.Validations
		}
	}
	hasMin, hasMax := false, false
	for _, v := range titleValidations {
		hasMin = hasMin || (v.Name == "min" && v.Value == "3")
		hasMax = hasMax || (v.Name == "max" && v.Value == "200")
	}
	if !hasMin || !hasMax {
		t.Errorf("title validations = %+v, want min=3 and max=200", titleValidations)
	}
	// Outgoing relation and its delete behavior.
	if len(got.RelationsOut) != 1 || got.RelationsOut[0].Target != "Category" || got.RelationsOut[0].OnDelete != "set_null" {
		t.Errorf("relationsOut = %+v, want one set_null relation to Category", got.RelationsOut)
	}
	if len(got.Indexes) != 1 || !strings.HasPrefix(got.Indexes[0].Name, "IX_") {
		t.Errorf("indexes = %+v, want one canonical IX_ name", got.Indexes)
	}
	// An entity with no permissions block explains without panicking.
	cat := callTool[explainResult](t, "explain_entity", map[string]any{"yaml": validYAML, "entity": "Category"}, Options{})
	if cat.Name != "Category" || len(cat.RelationsIn) != 1 {
		t.Errorf("Category explain = %+v, want one incoming relation", cat)
	}
	if !contains(got.Features, "audit") || !contains(got.Features, "soft_delete") {
		t.Errorf("features = %v, want audit+soft_delete (sorted)", got.Features)
	}
}

func contains(s []string, v string) bool {
	return slices.Contains(s, v)
}

func TestExplainUnknownEntityIsToolError(t *testing.T) {
	msgs := serveMessages(t, toolCallLine(1, "explain_entity", map[string]any{
		"yaml": validYAML, "entity": "Nope",
	}), Options{})
	outcome := decodeResult[toolOutcome](t, msgs[0])
	if !outcome.IsError || !strings.Contains(outcome.Content[0].Text, "unknown entity") {
		t.Errorf("outcome = %+v, want isError unknown entity", outcome)
	}
}

// TestGeneratePreviewDeterminismAB is the A/B determinism contract: the same
// preview request against the same model must answer byte-identally across
// server runs (fresh Serve each time), with content only on request.
func TestGeneratePreviewDeterminismAB(t *testing.T) {
	args := map[string]any{"yaml": validYAML, "bridge": "admin-alpine"}
	input := requestLine(1, "initialize", map[string]any{"protocolVersion": "2025-03-26"}) +
		toolCallLine(2, "generate_preview", args)
	runA := serveRaw(t, input, Options{Version: "test"})
	runB := serveRaw(t, input, Options{Version: "test"})
	if runA != runB {
		t.Fatalf("A/B mismatch: identical preview requests produced different bytes\nA: %s\nB: %s", runA, runB)
	}

	preview := callTool[previewResult](t, "generate_preview", args, Options{})
	if preview.FileCount == 0 || len(preview.Files) != preview.FileCount {
		t.Fatalf("preview = %+v, want files", preview)
	}
	if len(preview.Chain) == 0 || preview.Chain[len(preview.Chain)-1] != "bridges/admin" {
		t.Errorf("chain = %v, want adapter bridges/admin last", preview.Chain)
	}
	for _, f := range preview.Files {
		if len(f.SHA256) != 64 {
			t.Errorf("file %s sha256 = %q, want 64 hex chars", f.Path, f.SHA256)
		}
		if f.Content != "" {
			t.Errorf("file %s carried content without includeContent", f.Path)
		}
		if f.Size < 0 {
			t.Errorf("file %s negative size", f.Path)
		}
	}

	withContent := callTool[previewResult](t, "generate_preview", map[string]any{
		"yaml": validYAML, "bridge": "admin-alpine", "includeContent": true,
	}, Options{})
	anyContent := false
	hashes := map[string]string{}
	for _, f := range withContent.Files {
		if f.Content != "" {
			anyContent = true
		}
		hashes[f.Path] = f.SHA256
	}
	if !anyContent {
		t.Error("includeContent=true returned no file contents")
	}
	// A/B: hashes must agree between the listing and the content run.
	for _, f := range preview.Files {
		if hashes[f.Path] != f.SHA256 {
			t.Errorf("hash drift for %s between preview runs", f.Path)
		}
	}
}

// TestGeneratePreviewPackagesFallbackAB: a C# preview with no caller
// packages must render the pinned fallback versions (never Version=""),
// caller overrides must win, and empty overrides must not blank a version.
func TestGeneratePreviewPackagesFallbackAB(t *testing.T) {
	preview := callTool[previewResult](t, "generate_preview", map[string]any{
		"yaml": validYAML, "bridge": "csharp-rest", "includeContent": true,
	}, Options{})
	csproj := ""
	for _, f := range preview.Files {
		if strings.HasSuffix(f.Path, ".csproj") {
			csproj += f.Content
		}
	}
	if csproj == "" {
		t.Fatal("no .csproj content in csharp-rest preview")
	}
	if strings.Contains(csproj, `Version=""`) {
		t.Error("preview renders empty package versions; fallback set was not merged")
	}
	if !strings.Contains(csproj, "Microsoft.EntityFrameworkCore") {
		t.Error("preview does not reference EF Core packages at all")
	}

	overridden := callTool[previewResult](t, "generate_preview", map[string]any{
		"yaml": validYAML, "bridge": "csharp-rest", "includeContent": true,
		"packages": map[string]string{"ef_core": "0.0.0-previewtest", "npgsql_ef": ""},
	}, Options{})
	body := ""
	for _, f := range overridden.Files {
		if strings.HasSuffix(f.Path, ".csproj") {
			body += f.Content
		}
	}
	if !strings.Contains(body, `Version="0.0.0-previewtest"`) {
		t.Error("caller package override ef_core did not win over fallback")
	}
	if strings.Contains(body, `Version=""`) {
		t.Error("empty caller override blanked a fallback version")
	}
}

// TestGeneratePreviewSameSessionRepeatable: two identical calls inside ONE
// Serve session (with a different model in between) must answer identical
// bytes — catches cross-call bleed through shared renderer/template caches.
// Also recomputes sha256/size against the includeContent bodies.
func TestGeneratePreviewSameSessionRepeatable(t *testing.T) {
	otherYAML := strings.Replace(validYAML, "Mcp Shop", "Other Shop", 1)
	input := requestLine(1, "initialize", map[string]any{"protocolVersion": "2025-11-25"}) +
		toolCallLine(2, "generate_preview", map[string]any{"yaml": validYAML, "bridge": "admin-alpine", "includeContent": true}) +
		toolCallLine(3, "generate_preview", map[string]any{"yaml": otherYAML, "bridge": "admin-alpine", "includeContent": true}) +
		toolCallLine(4, "generate_preview", map[string]any{"yaml": validYAML, "bridge": "admin-alpine", "includeContent": true})
	msgs := serveMessages(t, input, Options{})
	if len(msgs) != 4 {
		t.Fatalf("want 4 responses, got %d", len(msgs))
	}
	texts := make([]toolOutcome, 3)
	for i, m := range msgs[1:] {
		texts[i] = decodeResult[toolOutcome](t, m)
	}
	if texts[0].Content[0].Text != texts[2].Content[0].Text {
		t.Fatal("same-session repeat preview diverged (cache bleed across calls)")
	}
	if texts[0].Content[0].Text == texts[1].Content[0].Text {
		t.Fatal("different models produced identical previews")
	}
	var preview previewResult
	if err := json.Unmarshal([]byte(texts[0].Content[0].Text), &preview); err != nil {
		t.Fatalf("decode preview: %v", err)
	}
	for _, f := range preview.Files {
		sum := sha256Of(f.Content)
		if sum != f.SHA256 {
			t.Errorf("file %s: listed sha256 %s != recomputed %s", f.Path, f.SHA256, sum)
		}
		if len(f.Content) != f.Size {
			t.Errorf("file %s: listed size %d != content length %d", f.Path, f.Size, len(f.Content))
		}
	}
}

func sha256Of(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// TestGeneratePreviewNeverWrites: preview against a temp OutputDir leaves
// the tree untouched (snapshot load is read-only, render is in memory).
func TestGeneratePreviewNeverWrites(t *testing.T) {
	outDir := t.TempDir()
	_ = callTool[previewResult](t, "generate_preview", map[string]any{
		"yaml": validYAML, "bridge": "admin-alpine",
	}, Options{OutputDir: outDir})
	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("preview wrote into OutputDir: %v", names)
	}
}

// TestOversizeLineResyncs: with a shrunken cap, an oversize line gets one
// -32600 (id null) and the following ping is still answered.
func TestOversizeLineResyncs(t *testing.T) {
	old := maxMessageBytes.Load()
	maxMessageBytes.Store(64)
	t.Cleanup(func() { maxMessageBytes.Store(old) })

	input := strings.Repeat("x", 500) + "\n" + requestLine(9, "ping", nil)
	msgs := serveMessages(t, input, Options{})
	if len(msgs) != 2 {
		t.Fatalf("want 2 responses (oversize error + ping), got %d", len(msgs))
	}
	if msgs[0].Error == nil || msgs[0].Error.Code != codeInvalidRequest || string(msgs[0].ID) != "null" {
		t.Errorf("oversize: want %d id null, got %+v id=%s", codeInvalidRequest, msgs[0].Error, msgs[0].ID)
	}
	if msgs[1].Error != nil {
		t.Errorf("ping after oversize: unexpected error %+v", msgs[1].Error)
	}
}

// TestIDShapesAndEnvelope: string and zero ids round-trip; an empty batch
// and a missing jsonrpc field are invalid requests, answered with id null
// (empty batch) / the request id (bad version).
func TestIDShapesAndEnvelope(t *testing.T) {
	input := `{"jsonrpc":"2.0","id":"abc","method":"ping"}` + "\n" +
		`{"jsonrpc":"2.0","id":0,"method":"ping"}` + "\n" +
		`[]` + "\n" +
		`{"id":9,"method":"ping"}` + "\n"
	msgs := serveMessages(t, input, Options{})
	if len(msgs) != 4 {
		t.Fatalf("want 4 responses, got %d", len(msgs))
	}
	if string(msgs[0].ID) != `"abc"` || string(msgs[1].ID) != "0" {
		t.Errorf("ids = %s, %s; want \"abc\" and 0 round-tripped", msgs[0].ID, msgs[1].ID)
	}
	if msgs[2].Error == nil || msgs[2].Error.Code != codeInvalidRequest || string(msgs[2].ID) != "null" {
		t.Errorf("empty batch: want %d id null, got %+v id=%s", codeInvalidRequest, msgs[2].Error, msgs[2].ID)
	}
	if msgs[3].Error == nil || msgs[3].Error.Code != codeInvalidRequest {
		t.Errorf("missing jsonrpc: want %d, got %+v", codeInvalidRequest, msgs[3].Error)
	}
	// Unknown argument fields are tool errors, not silent fallthroughs.
	outcomeMsgs := serveMessages(t, toolCallLine(1, "validate_domain", map[string]any{
		"yaml": validYAML, "domain_path": "typo.yaml",
	}), Options{})
	outcome := decodeResult[toolOutcome](t, outcomeMsgs[0])
	if !outcome.IsError {
		t.Errorf("unknown arg field: want isError tool result, got %+v", outcome)
	}
}

// TestGeneratePreviewAppliesAddonsAB pins the ordering contract: addons
// toggle templates during rendering, so they must be applied before the
// render — an after-render application silently makes --dapr a no-op.
func TestGeneratePreviewAppliesAddonsAB(t *testing.T) {
	base := callTool[previewResult](t, "generate_preview", map[string]any{
		"yaml": validYAML, "bridge": "csharp-rest",
	}, Options{})
	withDapr := callTool[previewResult](t, "generate_preview", map[string]any{
		"yaml": validYAML, "bridge": "csharp-rest", "addons": []string{"dapr"},
	}, Options{})

	paths := func(p previewResult) map[string]bool {
		out := make(map[string]bool, len(p.Files))
		for _, f := range p.Files {
			out[f.Path] = true
		}
		return out
	}
	basePaths, daprPaths := paths(base), paths(withDapr)
	extra := 0
	for p := range daprPaths {
		if !basePaths[p] {
			extra++
		}
	}
	if extra == 0 {
		t.Fatalf("addons:[dapr] changed nothing vs base preview (%d vs %d files); addons must apply before rendering", len(daprPaths), len(basePaths))
	}

	unknown := callTool[previewResult](t, "generate_preview", map[string]any{
		"yaml": validYAML, "bridge": "admin-alpine", "addons": []string{"nope"},
	}, Options{})
	if len(unknown.Warnings) != 1 || !strings.Contains(unknown.Warnings[0], `unknown addon "nope"`) {
		t.Errorf("warnings = %v, want one unknown-addon warning", unknown.Warnings)
	}
}

func TestPlanMigrationTool(t *testing.T) {
	t.Run("no snapshot means empty plan", func(t *testing.T) {
		// ComputeMigrationPlan treats a missing snapshot as a first
		// generation: no diff ops (the initial schema is created wholesale).
		outDir := t.TempDir()
		got := callTool[planResult](t, "plan_migration", map[string]any{"yaml": validYAML}, Options{OutputDir: outDir})
		if got.HasSnapshot {
			t.Error("hasSnapshot = true, want false for empty dir")
		}
		if got.OperationCount != 0 || len(got.Operations) != 0 {
			t.Errorf("operations = %+v, want empty plan without snapshot", got.Operations)
		}
	})
	t.Run("type change against snapshot", func(t *testing.T) {
		outDir := t.TempDir()
		snapPath := snapshot.Path(outDir)
		snap := &snapshot.Snapshot{
			FormatVersion: snapshot.FormatVersion,
			Entities: map[string]snapshot.EntityState{
				"Category": {Fields: map[string]string{"id": "uuid", "name": "string"}},
				"Product":  {Fields: map[string]string{"id": "uuid", "title": "string", "price": "string", "categoryId": "uuid"}},
			},
		}
		if err := snapshot.Save(snapPath, snap); err != nil {
			t.Fatalf("save snapshot: %v", err)
		}
		got := callTool[planResult](t, "plan_migration", map[string]any{"yaml": validYAML}, Options{OutputDir: outDir})
		if !got.HasSnapshot {
			t.Fatal("hasSnapshot = false, want true")
		}
		found := false
		for _, op := range got.Operations {
			if op.Kind == "alter_column" && op.Entity == "Product" && op.Column == "price" && op.OldDBType == "string" && op.DBType == "decimal" {
				found = true
			}
		}
		if !found {
			t.Errorf("operations = %+v, want alter_column Product.price string->decimal", got.Operations)
		}
		if got.SnapshotPath != filepath.Clean(snapPath) && got.SnapshotPath != snapPath {
			t.Errorf("snapshotPath = %q, want %q", got.SnapshotPath, snapPath)
		}
	})
	t.Run("explicit snapshotPath argument", func(t *testing.T) {
		custom := filepath.Join(t.TempDir(), "elsewhere-snapshot.json")
		snap := &snapshot.Snapshot{
			FormatVersion: snapshot.FormatVersion,
			Entities: map[string]snapshot.EntityState{
				"Category": {Fields: map[string]string{"id": "uuid", "name": "string"}},
				// Feature fields (audit/soft_delete) are part of the IR, so
				// an identical snapshot must carry them too.
				"Product": {Fields: map[string]string{"id": "uuid", "title": "string", "price": "decimal", "categoryId": "uuid", "createdAt": "datetime", "updatedAt": "datetime", "deletedAt": "datetime"}},
			},
		}
		if err := snapshot.Save(custom, snap); err != nil {
			t.Fatalf("save snapshot: %v", err)
		}
		// OutputDir points at an empty dir; the explicit path must win.
		got := callTool[planResult](t, "plan_migration", map[string]any{
			"yaml": validYAML, "snapshotPath": custom,
		}, Options{OutputDir: t.TempDir()})
		if !got.HasSnapshot {
			t.Fatal("hasSnapshot = false, want true via explicit snapshotPath")
		}
		// Identical snapshot and model: no operations at all.
		if got.OperationCount != 0 && len(got.Operations) != 0 {
			// Index creation from a new index is not a migration op; any
			// op here would be noise. (Create/drop/alter showed in the
			// sibling subtest; zero ops proves the path was honored.)
			t.Errorf("operations = %+v, want none against identical snapshot", got.Operations)
		}
	})
	t.Run("corrupt snapshot is a tool error", func(t *testing.T) {
		corrupt := filepath.Join(t.TempDir(), "snapshot.json")
		if err := os.WriteFile(corrupt, []byte("not json"), 0o644); err != nil {
			t.Fatal(err)
		}
		msgs := serveMessages(t, toolCallLine(1, "plan_migration", map[string]any{
			"yaml": validYAML, "snapshotPath": corrupt,
		}), Options{})
		outcome := decodeResult[toolOutcome](t, msgs[0])
		if !outcome.IsError {
			t.Errorf("corrupt snapshot: want isError tool result, got %+v", outcome)
		}
	})
}
