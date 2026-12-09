package server_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/catalog"
	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/server"
)

// Instructions of a gateway joining those of its servers, as agentgateway
// does: its own first, then each server's under its name.
const (
	gatewayGeneral = "This server is a gateway to a set of mcp servers."
	shopText       = "Shop is the online store of BigMart, Lithuania's largest chain. Prices are in euros, " +
		"with VAT. Confirm before changing the cart."
	routerText = "This server manages routers. Every tool takes a device: list_devices names them."
	joinedText = gatewayGeneral + "\n\n[shop]\n" + shopText + "\n\n[router]\n" + routerText
)

func joinedTools() []*mcp.Tool {
	return []*mcp.Tool{
		{Name: "shop_search_products", Description: "Search products by name.", Annotations: readOnly},
		{Name: "shop_get_cart", Description: "Show the cart.", Annotations: readOnly},
		{Name: "router_list_devices", Description: "List the routers.", Annotations: readOnly},
		{Name: "weather_get_forecast", Description: "Weather forecast for a place.", Annotations: readOnly},
	}
}

// joined serves a proxy in front of an upstream listing joinedTools with
// instructions text, forwarding at most limit characters of them in the
// handshake.
func joined(t *testing.T, text string, limit int) *mcp.ClientSession {
	t.Helper()
	list := func(context.Context, string) (catalog.Listing, error) {
		return catalog.Listing{Tools: joinedTools(), Instructions: text}, nil
	}
	opts := &server.Options{MaxInstructions: limit, SearchSchemas: searchSchemas}
	ts := httptest.NewServer(server.ProxyHandler(opts, catalog.NewStore(list, nil), newGate()))
	t.Cleanup(ts.Close)
	return connect(t, ts.URL+"/mcp")
}

// The handshake names every server with the first sentence of its
// instructions, and leaves the rest to come with its tools.
func TestHandshakeIndexesTheServers(t *testing.T) {
	t.Parallel()

	got := joined(t, joinedText, 3000).InitializeResult().Instructions

	assert.True(t, strings.HasPrefix(got, "This server gives access"), "the proxy's own guidance comes first")
	assert.Contains(t, got, gatewayGeneral)
	assert.Contains(t, got, "- shop: Shop is the online store of BigMart, Lithuania's largest chain.\n")
	assert.Contains(t, got, "- router: This server manages routers.")
	assert.Contains(t, got, server.ToolServerInstructions)
	assert.NotContains(t, got, "Confirm before changing the cart", "the rest comes with the tools")
	assert.NotContains(t, got, "cut here")
}

// When the index does not fit with its sentences, it names the servers
// alone, and the upstream's general part gets what room is left.
func TestATightHandshakeNamesTheServersAlone(t *testing.T) {
	t.Parallel()
	general := strings.Repeat("Gateway words. ", 100)
	text := general + "\n\n[shop]\n" + shopText + "\n\n[router]\n" + routerText

	got := joined(t, text, 400).InitializeResult().Instructions

	assert.Contains(t, got, "shop, router")
	assert.NotContains(t, got, "BigMart")
	assert.Contains(t, got, "Gateway words.")
	assert.Contains(t, got, "cut here", "the general part is cut")
}

// Each tool names its server, and the result carries the instructions of
// those servers, once each and whole.
func TestSearchCarriesTheServersOfTheToolsFound(t *testing.T) {
	t.Parallel()
	cs := joined(t, joinedText, 3000)

	out := structured[server.SearchOut](t, call(t, cs, server.ToolSearch, map[string]any{
		"queries": []string{"products in the shop", "cart", "weather forecast"},
	}))

	servers := map[string]string{}
	for _, r := range out.Results {
		for _, tl := range r.Tools {
			servers[tl.Name] = tl.Server
		}
	}
	assert.Equal(t, "shop", servers["shop_search_products"])
	assert.Equal(t, "shop", servers["shop_get_cart"])
	assert.Empty(t, servers["weather_get_forecast"], "its server gave no instructions")
	require.Contains(t, out.Servers, "shop")
	assert.Equal(t, shopText, out.Servers["shop"])
	named := map[string]bool{}
	for _, srv := range servers {
		named[srv] = true
	}
	for name := range out.Servers {
		assert.True(t, named[name], "%s comes only with a tool of its own", name)
	}
}

func TestSearchLeavesOutTheServersTheCallerKnows(t *testing.T) {
	t.Parallel()
	cs := joined(t, joinedText, 3000)

	out := structured[server.SearchOut](t, call(t, cs, server.ToolSearch, map[string]any{
		"query": "shop cart products", "knownServers": []string{"shop"},
	}))

	require.NotEmpty(t, out.Tools)
	assert.Equal(t, "shop", out.Tools[0].Server, "the tool still names its server")
	assert.NotContains(t, out.Servers, "shop")
}

// The words of a server's first sentence find its tools, though their own
// descriptions never use them.
func TestSearchFindsToolsByWhatTheirServerIs(t *testing.T) {
	t.Parallel()
	cs := joined(t, joinedText, 3000)

	out := structured[server.SearchOut](t, call(t, cs, server.ToolSearch, map[string]any{
		"query": "BigMart", "limit": 2,
	}))

	require.Len(t, out.Tools, 2)
	for _, tl := range out.Tools {
		assert.Equal(t, "shop", tl.Server, tl.Name)
	}
}

func TestDescribeCarriesTheServers(t *testing.T) {
	t.Parallel()
	cs := joined(t, joinedText, 3000)

	out := structured[server.DescribeOut](t, call(t, cs, server.ToolDescribe, map[string]any{
		"names": []string{"router_list_devices", "weather_get_forecast"},
	}))

	require.Len(t, out.Tools, 2)
	assert.Equal(t, "router", out.Tools[0].Server)
	assert.Empty(t, out.Tools[1].Server)
	assert.Equal(t, map[string]string{"router": routerText}, out.Servers)
}

func TestGetServerInstructions(t *testing.T) {
	t.Parallel()
	cs := joined(t, joinedText, 3000)

	both := structured[server.InstructionsOut](t, call(t, cs, server.ToolServerInstructions,
		map[string]any{"servers": []string{"shop", "router"}}))
	some := structured[server.InstructionsOut](t, call(t, cs, server.ToolServerInstructions,
		map[string]any{"servers": []string{"shop", "weather"}}))
	none := call(t, cs, server.ToolServerInstructions, map[string]any{"servers": []string{"weather"}})
	empty := call(t, cs, server.ToolServerInstructions, map[string]any{"servers": []string{}})

	assert.Equal(t, map[string]string{"shop": shopText, "router": routerText}, both.Servers)
	assert.Empty(t, both.Unknown)
	assert.Equal(t, map[string]string{"shop": shopText}, some.Servers)
	assert.Equal(t, []string{"weather"}, some.Unknown)
	assert.Equal(t, []string{"shop", "router"}, some.Available)
	assert.True(t, none.IsError)
	assert.Contains(t, text(none), "shop, router")
	assert.True(t, empty.IsError, "an empty list is not every server")
}

// A server's long instructions are cut in a search result, which says
// where to get them whole.
func TestLongServerInstructionsComeWholeOnlyOnRequest(t *testing.T) {
	t.Parallel()
	long := "Shop is a store. " + strings.Repeat("Ž", 9000)
	cs := joined(t, gatewayGeneral+"\n\n[shop]\n"+long, 3000)

	found := structured[server.SearchOut](t, call(t, cs, server.ToolSearch, map[string]any{"query": "shop cart"}))
	asked := structured[server.InstructionsOut](t, call(t, cs, server.ToolServerInstructions,
		map[string]any{"servers": []string{"shop"}}))

	assert.Less(t, len([]rune(found.Servers["shop"])), len([]rune(long)))
	assert.Contains(t, found.Servers["shop"], server.ToolServerInstructions+" returns them whole")
	assert.Equal(t, long, asked.Servers["shop"])
}

// Instructions that name no server, as a single server's, reach the
// handshake as before, and no tool names a server.
func TestInstructionsWithoutServersStayInTheHandshake(t *testing.T) {
	t.Parallel()
	cs := joined(t, "Temperatures are in degrees Celsius.", 3000)

	got := cs.InitializeResult().Instructions
	out := structured[server.SearchOut](t, call(t, cs, server.ToolSearch, map[string]any{"query": "weather"}))
	asked := call(t, cs, server.ToolServerInstructions, map[string]any{"servers": []string{"weather"}})

	assert.True(t, strings.HasSuffix(got, "Temperatures are in degrees Celsius."))
	assert.NotContains(t, got, server.ToolServerInstructions)
	assert.Empty(t, out.Servers)
	for _, tl := range out.Tools {
		assert.Empty(t, tl.Server)
	}
	assert.True(t, asked.IsError)
	assert.Contains(t, text(asked), "the handshake carries all of the upstream's")
}

// Every tool the server offers is named in logs and metrics as itself.
func TestEveryToolIsNamedInLogsAndMetrics(t *testing.T) {
	t.Parallel()
	cs := connect(t, proxy(t).url)

	res, err := cs.ListTools(t.Context(), nil)

	require.NoError(t, err)
	for _, tl := range res.Tools {
		assert.Equal(t, tl.Name, server.ToolName(tl.Name))
	}
}
