package catalog_test

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/catalog"
)

// gatewayInstructions are joined as agentgateway joins its targets'.
const gatewayInstructions = "This server is a gateway to a set of mcp servers.\n\n" +
	"[shop]\nShop is the online store of BigMart, Lithuania's largest chain. Prices are in euros.\n\n" +
	"[router]\nThis server manages routers.\nEvery tool takes a device.\n\n" +
	"[router_lab]\nThe lab router is reset every night."

func gatewayTools() []*mcp.Tool {
	return []*mcp.Tool{
		{Name: "shop_search_products", Description: "Search products by name."},
		{Name: "shop_get_cart", Description: "Show the cart."},
		{Name: "router_list_dhcp_leases", Description: "Addresses leased to devices."},
		{Name: "router_lab_reset", Description: "Reset the lab router."},
		{Name: "weather_get_forecast", Description: "Weather forecast for a place."},
	}
}

func gatewayCatalog(t *testing.T, text string) *catalog.Catalog {
	t.Helper()
	c, err := catalog.FromListing(t.Context(), catalog.Listing{Tools: gatewayTools(), Instructions: text}, nil)
	require.NoError(t, err)
	return c
}

func TestInstructionsSplitByServer(t *testing.T) {
	t.Parallel()
	c := gatewayCatalog(t, gatewayInstructions)

	assert.Equal(t, gatewayInstructions, c.Instructions())
	assert.Equal(t, "This server is a gateway to a set of mcp servers.", c.GeneralInstructions())
	assert.Equal(t, []catalog.Server{
		{
			Name:         "shop",
			Instructions: "Shop is the online store of BigMart, Lithuania's largest chain. Prices are in euros.",
		},
		{Name: "router", Instructions: "This server manages routers.\nEvery tool takes a device."},
		{Name: "router_lab", Instructions: "The lab router is reset every night."},
	}, c.Servers())
	got, ok := c.Server("router")
	require.True(t, ok)
	assert.Equal(t, "router", got.Name)
	_, ok = c.Server("weather")
	assert.False(t, ok)
}

// A tool goes to the server with the longest name its own begins with.
func TestToolsBelongToTheServerThatPrefixesThem(t *testing.T) {
	t.Parallel()
	c := gatewayCatalog(t, gatewayInstructions)

	assert.Equal(t, "shop", c.ServerOf("shop_get_cart"))
	assert.Equal(t, "router", c.ServerOf("router_list_dhcp_leases"))
	assert.Equal(t, "router_lab", c.ServerOf("router_lab_reset"))
	assert.Empty(t, c.ServerOf("weather_get_forecast"), "its server gave no instructions")
	assert.Empty(t, c.ServerOf("no_such_tool"))
}

// A header that prefixes no tool names no server: it stays in the text
// around it, so a server cannot be split by a line that only looks like one.
func TestAHeaderNoToolMatchesIsText(t *testing.T) {
	t.Parallel()
	text := "Gateway.\n\n[shop]\nUse euros.\n\n[note]\nThis is still the shop's.\n\n[router]\nRouters."

	c := gatewayCatalog(t, text)

	shop, ok := c.Server("shop")
	require.True(t, ok)
	assert.Equal(t, "Use euros.\n\n[note]\nThis is still the shop's.", shop.Instructions)
	_, ok = c.Server("note")
	assert.False(t, ok)
	assert.Len(t, c.Servers(), 2)
}

// The instructions of a single server, or of a gateway that does not
// prefix its tools, name no server and are all general.
func TestInstructionsWithoutServersAreGeneral(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"plain":      "Temperatures are in degrees Celsius.",
		"unprefixed": "Gateway.\n\n[forecasts]\nTemperatures are in degrees Celsius.",
		"empty":      "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := gatewayCatalog(t, text)

			assert.Equal(t, text, c.GeneralInstructions())
			assert.Empty(t, c.Servers())
			assert.Empty(t, c.ServerOf("weather_get_forecast"))
		})
	}
}

// A server's tools are found by what its instructions say it is, though
// their own descriptions never say it.
func TestSearchFindsToolsByTheirServersFirstSentence(t *testing.T) {
	t.Parallel()
	c := gatewayCatalog(t, gatewayInstructions)

	names, _ := searchNames(c, nil, "BigMart prices", 2)
	none, _ := searchNames(c, nil, "euros", 5)

	assert.ElementsMatch(t, []string{"shop_search_products", "shop_get_cart"}, names)
	assert.Empty(t, none, "only the first sentence is searched")
}

func TestFirstSentence(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"Shop is a store. Prices are in euros.", "Shop is a store."},
		{"shop.example.lt is a store. More.", "shop.example.lt is a store."},
		{"No full stop here", "No full stop here"},
		{"First line\nstill the sentence.\n\nNext paragraph.", "First line still the sentence."},
		{"  Spaced   out?  Yes.", "Spaced out?"},
		{strings.Repeat("word ", 50), strings.TrimSpace(strings.Repeat("word ", 8)) + "…"},
	} {
		assert.Equal(t, tc.want, catalog.FirstSentence(tc.in, 40), tc.in)
	}
}
