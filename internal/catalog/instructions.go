package catalog

import (
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Server is a server behind the upstream, as the upstream's instructions
// name it, with the instructions it gave.
type Server struct {
	// Name is the server's name, as the upstream names it and prefixes
	// the names of its tools.
	Name string
	// Instructions are the server's own, as the upstream passed them on.
	Instructions string
}

// Summary is the first sentence of the server's instructions, cut at
// limit characters.
func (s Server) Summary(limit int) string { return FirstSentence(s.Instructions, limit) }

// header is where a gateway that joins the instructions of many servers
// starts one server's: a line holding the server's name in square brackets,
// after a blank line. agentgateway joins them so, naming each by its
// target, the name that also prefixes the target's tools. start is where
// the blank line begins, body where the server's text does.
type header struct {
	name        string
	start, body int
}

// headers finds the headers in text.
func headers(text string) []header {
	var out []header
	for from := 0; ; {
		i := strings.Index(text[from:], "\n\n[")
		if i < 0 {
			return out
		}
		start := from + i
		open := start + len("\n\n[")
		from = open
		end := strings.Index(text[open:], "]\n")
		if end < 0 {
			return out
		}
		if name := text[open : open+end]; validName(name) {
			out = append(out, header{name: name, start: start, body: open + end + len("]\n")})
			from = open + end
		}
	}
}

// validName reports whether name can name a gateway's target: a letter or
// digit, then letters, digits, '_', '-' or '.'.
func validName(name string) bool {
	if name == "" || len(name) > maxServerName {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '_' || r == '-' || r == '.'):
		default:
			return false
		}
	}
	return true
}

// maxServerName bounds a server's name.
const maxServerName = 128

// instructions are an upstream's instructions split by server.
type instructions struct {
	// whole is the text as the upstream gave it.
	whole string
	// general is the part that belongs to no one server: all of it, when
	// the text names no server.
	general string
	// servers are the servers named, in the order given.
	servers []Server
	// byName finds a server among servers.
	byName map[string]int
	// serverOf maps a tool's name to its server's.
	serverOf map[string]string
}

// splitInstructions splits text, an upstream's instructions, into the part
// for no one server and the parts of the servers it names, and maps tools
// to those servers by the prefix of their names. A section counts only when
// some tool's name begins with its name and an underscore, as a gateway
// that prefixes tools names them: text that only looks like a header stays
// in the section around it. A tool goes to the server with the longest
// name its own begins with.
func splitInstructions(text string, tools []*mcp.Tool) instructions {
	in := instructions{whole: text, general: text, byName: map[string]int{}, serverOf: map[string]string{}}
	if text == "" {
		return in
	}
	prefixed := func(name string) bool {
		for _, t := range tools {
			if strings.HasPrefix(t.Name, name+"_") {
				return true
			}
		}
		return false
	}
	type cut struct{ start, body, end int } // header start, body start, body end
	var cuts []cut
	for _, h := range headers(text) {
		name := h.name
		if _, dup := in.byName[name]; dup || !prefixed(name) {
			continue
		}
		if len(cuts) > 0 {
			cuts[len(cuts)-1].end = h.start
		}
		cuts = append(cuts, cut{start: h.start, body: h.body, end: len(text)})
		in.byName[name] = len(in.servers)
		in.servers = append(in.servers, Server{Name: name})
	}
	if len(cuts) == 0 {
		return in
	}
	in.general = strings.TrimSpace(text[:cuts[0].start])
	for i, c := range cuts {
		in.servers[i].Instructions = strings.TrimSpace(text[c.body:c.end])
	}
	for _, t := range tools {
		best := ""
		for _, s := range in.servers {
			if len(s.Name) > len(best) && strings.HasPrefix(t.Name, s.Name+"_") {
				best = s.Name
			}
		}
		if best != "" {
			in.serverOf[t.Name] = best
		}
	}
	return in
}

// FirstSentence returns the first sentence of s, its whitespace folded,
// cut at limit characters at a word boundary with an ellipsis when longer.
func FirstSentence(s string, limit int) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "\n\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.Join(strings.Fields(s), " ")
	if i := sentenceEnd(s); i >= 0 {
		s = s[:i+1]
	}
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	cut := string([]rune(s)[:limit])
	if i := strings.LastIndexByte(cut, ' '); i >= 0 && utf8.RuneCountInString(cut[:i]) > limit/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:") + "…"
}

// sentenceEnd returns the index of the full stop, question or exclamation
// mark that ends the first sentence of s, one followed by a space, or -1.
func sentenceEnd(s string) int {
	for i := 0; i+1 < len(s); i++ {
		switch s[i] {
		case '.', '?', '!':
			if s[i+1] == ' ' {
				return i
			}
		}
	}
	return -1
}
