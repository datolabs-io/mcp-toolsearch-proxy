package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/datolabs-io/mcp-toolsearch-proxy/internal/catalog"
)

// ToolServerInstructions returns the instructions of servers behind the
// upstream, by name.
const ToolServerInstructions = "get_server_instructions"

// Limits on servers' instructions.
const (
	// indexRunes bounds a server's line in the handshake's index: the
	// first sentence of its instructions, which usually says what it is for.
	indexRunes = 160
	// maxResultInstructions bounds a server's instructions in a
	// search_tools or describe_tool result, so that one server cannot flood
	// it; get_server_instructions returns them whole.
	maxResultInstructions = 8000
	// maxServersAsked bounds the servers get_server_instructions takes at
	// once, and maxKnownServers those a search may say it knows.
	maxServersAsked = 10
	maxKnownServers = 100
)

// upstreamPreamble introduces the upstream server's instructions.
const upstreamPreamble = "\n\nThe upstream server's own instructions follow. They describe the tools reached " +
	"through search_tools and the call tools, by their upstream names.\n\n"

// indexPreamble introduces the index of the servers behind the upstream.
const indexPreamble = "Servers behind the upstream with instructions of their own follow, each with the first " +
	"sentence of them. Read a server's instructions before you first use its tools: search_tools returns them " +
	"with its tools, under servers, and " + ToolServerInstructions + " returns them by name. Each tool found " +
	"names its server.\n"

// cutNote ends upstream instructions cut at the limit.
const cutNote = "\n\n[The upstream server's instructions are cut here: they are longer than this proxy forwards.]"

// resultCutNote ends a server's instructions cut in a search or describe
// result.
const resultCutNote = "\n\n[Cut here: " + ToolServerInstructions + " returns them whole.]"

// capInstructions returns s, or its first limit characters followed by
// cutNote when it is longer.
func capInstructions(s string, limit int) string {
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + cutNote
}

// handshakeText is what the handshake forwards of c's instructions, after
// the proxy's own, in at most limit characters, its notes aside. With no
// servers named, that is the upstream's text, cut at the limit. With
// servers, it is the part for no one server and an index of the servers,
// each with the first sentence of its own: the rest comes with their
// tools. The index comes first: when the two do not fit, the index names
// the servers alone, and the general part gets what is left.
func handshakeText(c *catalog.Catalog, limit int) string {
	servers := c.Servers()
	if len(servers) == 0 {
		return capInstructions(c.Instructions(), limit)
	}
	index := serverIndex(servers, true)
	if utf8.RuneCountInString(index) > limit {
		index = serverIndex(servers, false)
	}
	index = capInstructions(index, limit)
	general := c.GeneralInstructions()
	room := limit - utf8.RuneCountInString(index)
	switch {
	case general == "" || room <= 0:
		return index
	default:
		return capInstructions(general, room) + "\n\n" + index
	}
}

// serverIndex lists servers, each with the first sentence of its
// instructions when summaries is true, or by name alone, in one line.
func serverIndex(servers []catalog.Server, summaries bool) string {
	var sb strings.Builder
	sb.WriteString(indexPreamble)
	if !summaries {
		names := make([]string, 0, len(servers))
		for _, s := range servers {
			names = append(names, s.Name)
		}
		sb.WriteString(strings.Join(names, ", "))
		return sb.String()
	}
	for i, s := range servers {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString("- " + s.Name)
		if line := s.Summary(indexRunes); line != "" {
			sb.WriteString(": " + line)
		}
	}
	return sb.String()
}

// serversOf returns the instructions of the servers of tools, by name,
// each cut at maxResultInstructions, leaving out those known, which the
// caller says it has read. It returns nil when there are none.
func serversOf(c *catalog.Catalog, tools []string, known []string) map[string]string {
	var out map[string]string
	for _, name := range tools {
		srv := c.ServerOf(name)
		if srv == "" || slices.Contains(known, srv) {
			continue
		}
		if _, done := out[srv]; done {
			continue
		}
		s, ok := c.Server(srv)
		if !ok {
			continue
		}
		if out == nil {
			out = map[string]string{}
		}
		out[srv] = resultInstructions(s.Instructions)
	}
	return out
}

// resultInstructions returns s, or its first maxResultInstructions
// characters and a note that get_server_instructions has the rest.
func resultInstructions(s string) string {
	if utf8.RuneCountInString(s) <= maxResultInstructions {
		return s
	}
	return string([]rune(s)[:maxResultInstructions]) + resultCutNote
}

// checkKnown checks the servers a caller says it knows.
func checkKnown(known []string) error {
	if len(known) > maxKnownServers {
		return fmt.Errorf("knownServers: at most %d", maxKnownServers)
	}
	for _, name := range known {
		if len(name) > maxNameBytes {
			return errors.New("knownServers: a name is too long: give names as servers gave them")
		}
	}
	return nil
}

// knownServersSchema describes the knownServers input of search_tools and
// describe_tool.
const knownServersDescription = "Names of servers whose instructions you already have, from an earlier " +
	"result: their instructions are left out of this one."

// InstructionsIn is the input of get_server_instructions.
type InstructionsIn struct {
	Servers []string `json:"servers" jsonschema:"Names of servers, as search_tools or the handshake gave them; at most 10."`
}

// InstructionsOut is the output of get_server_instructions.
type InstructionsOut struct {
	Servers map[string]string `json:"servers"           jsonschema:"Each server asked for that is known, with its instructions, whole."`
	Unknown []string          `json:"unknown,omitempty" jsonschema:"Names asked for that no server has."`
	// Available names the servers there are, when some name is unknown.
	Available []string `json:"available,omitempty" jsonschema:"When a name is unknown, the servers with instructions."`
}

// serverInstructions returns the whole instructions of the servers asked
// for. A name no server has is an error when no other is known, and is
// listed with the servers there are otherwise.
func (t *tools) serverInstructions(
	ctx context.Context, req *mcp.CallToolRequest, in InstructionsIn,
) (*mcp.CallToolResult, InstructionsOut, error) {
	switch {
	case len(in.Servers) == 0:
		return nil, InstructionsOut{}, errors.New("servers is empty: give the names of servers, " +
			"as search_tools results name them")
	case len(in.Servers) > maxServersAsked:
		return nil, InstructionsOut{}, fmt.Errorf("at most %d servers at a time", maxServersAsked)
	}
	for _, name := range in.Servers {
		if len(name) > maxNameBytes {
			return nil, InstructionsOut{}, errors.New("a server name is too long: give names as " +
				"search_tools results name them")
		}
	}
	c, err := t.catalog(ctx, req, false)
	if err != nil {
		return nil, InstructionsOut{}, err
	}
	out := InstructionsOut{Servers: map[string]string{}}
	for _, name := range in.Servers {
		if s, ok := c.Server(name); ok {
			out.Servers[name] = s.Instructions
		} else if !slices.Contains(out.Unknown, name) {
			out.Unknown = append(out.Unknown, name)
		}
	}
	if len(out.Unknown) == 0 {
		return nil, out, nil
	}
	for _, s := range c.Servers() {
		out.Available = append(out.Available, s.Name)
	}
	if len(out.Servers) == 0 {
		if len(out.Available) == 0 {
			return nil, InstructionsOut{}, errors.New("no server behind the upstream gives instructions " +
				"of its own: the handshake carries all of the upstream's")
		}
		return nil, InstructionsOut{}, fmt.Errorf("no server is called %s; servers with instructions: %s",
			strings.Join(out.Unknown, ", "), strings.Join(out.Available, ", "))
	}
	return nil, out, nil
}
