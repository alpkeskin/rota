# Rota in Claude Code

Add Rota as an HTTP MCP server with the proxy user's credentials:

```bash
claude mcp add --transport http rota https://rota.example.com/mcp \
  --header "Authorization: Basic $(printf '%s' 'alice:secret' | base64)"
```

Then ask Claude, for example: "fetch https://example.com from a US IP with fetch_url".
`/mcp` in Claude Code lists the server and its two tools, `fetch_url` and `get_proxy`.
