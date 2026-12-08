package server_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/catalog"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/server"
)

// namedUpstream is a fake upstream with one tool and instructions of its
// own, which remembers the tools called through it.
type namedUpstream struct {
	tool, instructions string
	mu                 sync.Mutex
	called             []string
}

func (u *namedUpstream) CallTool(_ context.Context, _, name string, _ json.RawMessage) (*mcp.CallToolResult, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.called = append(u.called, name)
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: u.tool}}}, nil
}

func (u *namedUpstream) list(context.Context, string) (catalog.Listing, error) {
	return catalog.Listing{
		Tools: []*mcp.Tool{{
			Name: u.tool, Description: "Read the " + u.tool + " records.",
			Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
		}},
		Instructions: u.instructions,
	}, nil
}

func (u *namedUpstream) calls() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.called...)
}

// One caller, with the same token on two routes, gets each route's own
// tools and instructions, and each call reaches that route's upstream only.
func TestRoutesKeepUpstreamsApart(t *testing.T) {
	t.Parallel()
	home := &namedUpstream{tool: "home_records", instructions: "Home's own guidance."}
	work := &namedUpstream{tool: "work_records", instructions: "Work's own guidance."}
	ts := httptest.NewServer(server.RoutesHandler(&server.Options{MaxInstructions: 1000}, []server.Route{
		{Path: "/mcp/home", Store: catalog.NewStore(home.list, nil), Caller: home},
		{Path: "/mcp/work", Store: catalog.NewStore(work.list, nil), Caller: work},
	}))
	t.Cleanup(ts.Close)
	const token = "Bearer same"

	for _, tc := range []struct {
		path       string
		own, other *namedUpstream
	}{
		{"/mcp/home", home, work},
		{"/mcp/work", work, home},
	} {
		cs := connectWith(t, ts.URL+tc.path, token)
		instructions := cs.InitializeResult().Instructions
		assert.Contains(t, instructions, tc.own.instructions, tc.path)
		assert.NotContains(t, instructions, tc.other.instructions, tc.path)

		found, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
			Name: server.ToolSearch, Arguments: map[string]any{"query": "records"},
		})
		require.NoError(t, err)
		require.NotEmpty(t, found.Content)
		content, ok := found.Content[0].(*mcp.TextContent)
		require.True(t, ok)
		text := content.Text
		assert.Contains(t, text, tc.own.tool, tc.path)
		assert.NotContains(t, text, tc.other.tool, tc.path)

		other, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
			Name: server.ToolCallRead, Arguments: map[string]any{"name": tc.other.tool},
		})
		require.NoError(t, err)
		assert.True(t, other.IsError, "%s: the other upstream's tool is not this route's", tc.path)
		own, err := cs.CallTool(t.Context(), &mcp.CallToolParams{
			Name: server.ToolCallRead, Arguments: map[string]any{"name": tc.own.tool},
		})
		require.NoError(t, err)
		assert.False(t, own.IsError, "%s: %v", tc.path, own.Content)
	}

	assert.Equal(t, []string{"home_records"}, home.calls())
	assert.Equal(t, []string{"work_records"}, work.calls())
	status, body := get(t, ts, "/mcp")
	assert.Equal(t, http.StatusNotFound, status)
	assert.NotContains(t, body, "home")
}
