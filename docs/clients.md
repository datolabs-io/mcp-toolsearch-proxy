# Connecting a client

Clients connect to the route that leads to the proxy, such as a gateway's `/mcp/search`, not to the upstream. The
examples use `https://mcp.example.com/mcp/search`.

## What allowing reads grants

Seven tools reach the model. `search_tools`, `describe_tool` and `get_server_instructions` only read the catalog.
`call_read_tool` calls tools the upstream marks read-only, and `call_read_tools` calls several of them at once.
`call_write_tool` calls tools the upstream marks as writes that only add (`destructiveHint: false`), and reads.
`call_destructive_tool` calls any tool. The point of the split is to let the first five run without asking, choose for
`call_write_tool`, and keep asking before every `call_destructive_tool`. Writes are never batched, so each one keeps
its own approval. `-max-batch-calls 0` leaves `call_read_tools` out.

Be clear about what that standing grant covers. Allowing `call_read_tool` or `call_read_tools` once allows every tool
the upstream marks read-only, on every server behind it, including servers added to the upstream later. The proxy
decides "read-only" from the tools' own annotations: a tool counts as read-only when it is marked `readOnlyHint` and not
also `destructiveHint`, and a name the upstream lists more than once only when every copy is. So the grant is only as
trustworthy as the server that sets the hint: a server that marks a write as read-only gets that write through
`call_read_tool` without a prompt. The check reads the caller's catalog, so a tool that loses its hint upstream is still
called as a read until the catalog is listed again, at most `-catalog-max-age` later. The gateway's authorization rules
still apply to every call.

Allowing `call_write_tool` grants the same for writes: every tool the upstream marks `destructiveHint: false`, on
every server behind it, runs without a prompt. A tool counts as one that only adds when it is not read-only and its
server sets `destructiveHint` to `false` explicitly; a missing hint means `true`, as the spec says, so a server that
annotates nothing has all of its writes behind `call_destructive_tool`. A name the upstream lists more than once counts
as destructive if any copy is.

When a server's annotations can't be trusted, list its tools in `-write-tools` (`TOOLSEARCH_WRITE_TOOLS`), by name or
by pattern such as `github_*`. The proxy then treats them as destructive writes whatever the upstream says, so
`call_read_tool` and `call_write_tool` refuse them and they need `call_destructive_tool`. The setting can only move
tools towards more asking, never less.

## claude.ai

1. In **Customize > Connectors**, choose **Add custom connector**, give it a name and the proxy route's URL, such as
   `https://mcp.example.com/mcp/search`.
2. Sign in when asked. The gateway runs the OAuth flow; the proxy only passes the token on.
3. In the connector's tool permissions, set `search_tools`, `describe_tool`, `call_read_tool` and `call_read_tools` to
   always allow, and leave `call_destructive_tool` asking for approval. Set `call_write_tool` to always allow if
   writes that only add may run unasked, or leave it asking. Choosing "Allow always" on the first approval request of
   a tool does the same for that tool.

A client session keeps the tool list it started with. After an upgrade from a proxy without `call_destructive_tool`,
reconnect the connector, or start a new session, before destructive calls work again: until then `call_write_tool`
refuses them and the session has no tool that takes them.

## Claude Code

```bash
claude mcp add --transport http toolsearch https://mcp.example.com/mcp/search
```

Run `/mcp` in Claude Code to sign in. For an upstream that takes a fixed token instead of OAuth, pass it with
`--header "Authorization: Bearer <token>"`.

Claude Code names the tools `mcp__<name>__<tool>`, after the name given to `claude mcp add`. To let reads run without
asking, allow the five read tools in `.claude/settings.json` (or `~/.claude/settings.json` for every project) and
leave `call_write_tool` and `call_destructive_tool` out, so they keep asking (add `call_write_tool` to let writes that
only add run too):

```json
{
  "permissions": {
    "allow": [
      "mcp__toolsearch__search_tools",
      "mcp__toolsearch__describe_tool",
      "mcp__toolsearch__get_server_instructions",
      "mcp__toolsearch__call_read_tool",
      "mcp__toolsearch__call_read_tools"
    ]
  }
}
```

## Over stdio

Clients that start servers as local commands, such as Claude Desktop or Cursor, can run the proxy itself with
`-transport stdio`. It then speaks MCP on standard input and output, and logs to standard error.

```json
{
  "mcpServers": {
    "toolsearch": {
      "command": "mcp-toolsearch-proxy",
      "args": ["-transport", "stdio", "-upstream", "http://127.0.0.1:9000/mcp", "-embedder", "none"]
    }
  }
}
```

There is no caller's token over stdio, and the proxy takes none of its own
([ADR 9](decisions/0009-stdio-sends-no-token.md)), so every request upstream goes without an `Authorization` header.
That works only with an upstream that needs no authentication, such as a local server with many tools. For one that
checks tokens, run the proxy over HTTP and connect the client to it with the token, as above.

## Server instructions are cut by the client

Clients cut a server's instructions: Claude Code keeps the first 4,096 characters by default
(`CLAUDE_CODE_MAX_MCP_DESCRIPTION_LENGTH` changes it), and whatever comes after is lost without a sign. The proxy keeps
its handshake under that: its own guidance and at most `-max-instructions` characters (3,000 by default) of the
upstream's.

Behind a gateway that joins the instructions of many servers under their names, as agentgateway does, the handshake
carries only an index of the servers, each with the first sentence of its instructions. Each server's instructions
reach the model whole with its tools: `search_tools` and `describe_tool` name each tool's server and return the
instructions of those servers once a result, and `get_server_instructions` returns them by name. A model passes the
servers it has read in `knownServers` to leave them out of later results. So start a server's instructions with one
sentence that says what it is and what else it is called: that sentence is what the model sees before it searches,
and search reads it too.

From a single server, the handshake carries its instructions as they are, cut at the limit: put what matters first.
`-max-instructions 0` stops forwarding them in the handshake; `search_tools`, `describe_tool` and
`get_server_instructions` still return a gateway's servers' instructions.

## When you don't need this

The proxy pays off when a client would otherwise load every tool's definition up front. Clients that already defer MCP
tools and search them on demand, as Claude Code does by default, gain less: they see the tool names but load
definitions only when needed. The proxy can still help there with a catalog too large even for the list of names,
with search in languages other than the tools', and with one read/write split across every server, but measure before
adding a hop.
