# 11. Each server's instructions come whole, with its tools

Date: 2026-12-09 · Status: accepted

## Context

MCP gives a server one `instructions` string, which a client puts in the model's context. A gateway that aggregates
servers joins theirs into its one string: agentgateway writes its own text, then each target's under a `[name]` line.
The proxy forwarded that string in its handshake, cut at `-max-instructions` (10,000 characters), and clients cut it
again: Claude Code keeps 4,096 characters of a server's instructions. Behind a gateway of a few dozen servers, only the
first few servers' instructions reached a model, and which ones depended on the order of the gateway's targets. A
server could not rely on the instructions it wrote ever being read.

Every upstream tool is reached through `search_tools`, and a tool result is the one channel every client hands the
model whole. The proxy keeps no session (ADR 2), so it cannot remember which instructions a caller has already seen.

Other aggregators were looked at. agentgateway joins and never cuts, leaving the cut to the client. Claude Code keeps
each connected server's instructions apart and cuts each on its own, so one server never pushes out another. 1MCP keeps
them per server and hands an agent a short index, with a command that prints one server's instructions before its
tools are used. Resources and prompts were ruled out: clients do not put them in the model's context on their own.

## Decision

The catalog splits the upstream's instructions by server where a gateway marks them, a `[name]` line after a blank
line, and counts a header only when some tool's name begins with `name_`, as agentgateway prefixes them. A tool belongs
to the server with the longest name that prefixes it.

- The handshake carries the proxy's guidance, the part for no one server and an index of the servers, each with the
  first sentence of its instructions, or by name alone when that does not fit `-max-instructions`. Its default falls
  to 3,000 characters, so that the whole handshake fits within what Claude Code keeps.
- `search_tools` and `describe_tool` name each tool's `server` and return, under `servers`, the instructions of the
  servers of the tools in the result, once each, cut at 8,000 characters. The caller names in `knownServers` the
  servers it has read, to leave them out: the proxy holds no session to remember them. A model that forgets pays in
  tokens, not in correctness.
- A seventh tool, `get_server_instructions`, returns servers' instructions whole, by name, for a tool called without
  a search before it. An empty list is an error, not every server.
- Lexical search reads the first sentence of each tool's server's instructions, at half the weight of its
  description and without adding to its length, so a query naming what a server is for finds its tools. The text the
  model embeds is unchanged.

Instructions that name no server, as a single server's or a gateway's that does not prefix its tools, are forwarded
in the handshake as before, cut at the limit.

## Consequences

The handshake is shorter than before for every conversation, used or not; each server's instructions cost tokens once
a conversation reaches its tools, and again in a later search only if the model does not pass `knownServers`. A server
author can rely on the model having read its instructions before its tools are called, if the model follows the
guidance, and should start them with one sentence saying what the server is and what else it is called: that is what
the index shows and search reads.

The split relies on agentgateway's format. Another gateway's joined text, or a server's own text that holds a line
like `[name]` naming a real target, is split as the format reads it; a header no tool matches stays text. Servers
without instructions are not in the index, since nothing in the protocol names them.
