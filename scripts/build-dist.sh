#!/bin/sh
set -eu

cd "$(dirname "$0")/.."
mkdir -p dist
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
    target_os=${target%/*}
    target_arch=${target#*/}
    binary="dist/api-to-mcp_${target_os}_${target_arch}"
    if [ "$target_os" = windows ]; then
        binary="${binary}.exe"
    fi
    echo "Building $target"
    CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch" \
        go build -trimpath -ldflags='-s -w' -o "$binary" .
done

# Hash precisely the artifacts produced above, including on subsequent runs.
cd dist
if command -v sha256sum >/dev/null 2>&1; then
    sha256sum api-to-mcp_linux_amd64 api-to-mcp_linux_arm64 \
        api-to-mcp_darwin_amd64 api-to-mcp_darwin_arm64 \
        api-to-mcp_windows_amd64.exe api-to-mcp_windows_arm64.exe > SHA256SUMS
else
    shasum -a 256 api-to-mcp_linux_amd64 api-to-mcp_linux_arm64 \
        api-to-mcp_darwin_amd64 api-to-mcp_darwin_arm64 \
        api-to-mcp_windows_amd64.exe api-to-mcp_windows_arm64.exe > SHA256SUMS
fi
