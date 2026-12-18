#!/bin/zsh
set -eu
cd "${0:A:h}/demo"
export PATH="$PATH:/opt/homebrew/bin:/usr/local/go/bin:/usr/local/bin"
export GOWORK=off GOPROXY=off GOTOOLCHAIN=local
if ! command -v go >/dev/null 2>&1; then
  echo '请先安装 Go 1.24 或更高版本。'
  exit 1
fi
echo '将启动临时的本机语音信箱。关闭此窗口或按 Ctrl+C 即可停止。'
exec go run -buildvcs=false . -open
