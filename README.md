# mcp-remote-lite

`mcp-remote-lite` is a small standalone bridge that lets a local MCP client talk to a remote MCP endpoint.

It:

- reads MCP JSON-RPC messages from `stdin`
- sends them to the remote URL over HTTP
- writes MCP responses back to `stdout`

## Build

If `go` is on your `PATH`:

```powershell
go build -trimpath -o dist\mcp-remote-lite.exe .\cmd\mcp-remote-lite
```

If Go is installed at `C:\go\bin\go.exe`:

```powershell
& 'C:\go\bin\go.exe' build -trimpath -o dist\mcp-remote-lite.exe .\cmd\mcp-remote-lite
```

If your environment blocks the default Go cache location:

```powershell
$env:GOCACHE='C:\path\to\project\.gocache'
& 'C:\go\bin\go.exe' build -trimpath -o dist\mcp-remote-lite.exe .\cmd\mcp-remote-lite
```

For multi-platform builds:

```powershell
.\build.ps1
```

## Usage

Basic example:

```powershell
.\dist\mcp-remote-lite.exe --header "Authorization:Bearer<access>:<secret>" "https://your-server/api/ext/mcp/<id>/comms"
```

Useful flags:

- `--header "Name:Value"` adds an HTTP header
- `--insecure` disables TLS certificate verification
- `--verbose` writes bridge logs to `stderr`

## Codex Config

Example `config.toml` entry using `mcp-lite.exe`:

```toml
[mcp_servers.my_remote_server]
command = 'C:\path\to\mcp-lite.exe'
args = [
  "--header",
  "Authorization:Bearer<access_key>:<secret_key>",
  "https://your-server/api/ext/mcp/<mcp_id>/comms",
]
startup_timeout_sec = 90
```

Replace:

- `C:\path\to\mcp-lite.exe` with your local executable path
- `<access_key>` and `<secret_key>` with your credentials
- `<mcp_id>` with the remote MCP endpoint ID

After updating `C:\Users\pkapaleeswaran\.codex\config.toml`, restart Codex so it reloads the MCP config.
