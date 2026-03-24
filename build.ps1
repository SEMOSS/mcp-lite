$ErrorActionPreference = "Stop"

$targets = @(
  @{ GOOS = "windows"; GOARCH = "amd64"; Output = "dist/mcp-remote-lite-windows-amd64.exe" },
  @{ GOOS = "windows"; GOARCH = "arm64"; Output = "dist/mcp-remote-lite-windows-arm64.exe" },
  @{ GOOS = "linux"; GOARCH = "amd64"; Output = "dist/mcp-remote-lite-linux-amd64" },
  @{ GOOS = "linux"; GOARCH = "arm64"; Output = "dist/mcp-remote-lite-linux-arm64" },
  @{ GOOS = "darwin"; GOARCH = "amd64"; Output = "dist/mcp-remote-lite-darwin-amd64" },
  @{ GOOS = "darwin"; GOARCH = "arm64"; Output = "dist/mcp-remote-lite-darwin-arm64" }
)

New-Item -ItemType Directory -Force -Path dist | Out-Null

foreach ($target in $targets) {
  Write-Host "Building $($target.Output)"
  $env:GOOS = $target.GOOS
  $env:GOARCH = $target.GOARCH
  go build -trimpath -ldflags="-s -w" -o $target.Output ./cmd/mcp-remote-lite
}
