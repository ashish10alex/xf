#!/bin/bash

# Keeps `xf web` running on a fixed port (macOS), so the xf app that Chrome
# installs from the page ("Install page as app") opens at once: that app is a
# window onto 127.0.0.1:<port>, and cannot start xf web itself. See "xf as a
# Mac app" in docs/xf-web.md.
#
#   xf-web-agent.sh install [port]   write and start the agent (default port 7777)
#   xf-web-agent.sh restart          start it again, on the xf now installed
#   xf-web-agent.sh uninstall        stop and remove it
#   xf-web-agent.sh print [port]     show the plist without installing it

set -euo pipefail

label=dev.xf.web
plist=~/Library/LaunchAgents/$label.plist
log=~/Library/Logs/xf-web.log

xf_bin=$(command -v xf || true)
cmd=${1:-}
port=${2:-7777}

# launchd gives an agent a bare PATH, so give it the login shell's, which has
# dataform, node (nvm, say), gcloud and dbt.
make_plist() {
  local shell_path
  shell_path=$(/bin/zsh -lic 'printf "\nXFPATH=%s\n" "$PATH"' 2>/dev/null | sed -n 's/^XFPATH=//p' | tail -1)
  cat <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key>
  <array>
    <string>$xf_bin</string>
    <string>web</string>
    <string>--port</string><string>$port</string>
    <string>--no-open</string>
    <string>--web-auto-exit-seconds</string><string>0</string>
  </array>
  <key>WorkingDirectory</key><string>$HOME</string>
  <key>EnvironmentVariables</key>
  <dict><key>PATH</key><string>${shell_path:-/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin}</string></dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>StandardOutPath</key><string>$log</string>
  <key>StandardErrorPath</key><string>$log</string>
</dict>
</plist>
PLIST
}

# load starts the agent afresh from its plist, stopping an earlier copy
# first. launchd pins an agent to the signature of the binary it was loaded
# with, so after a new build `launchctl kickstart -k` has macOS kill the
# first launch, and the next waits ThrottleInterval: loading it again pins
# the new binary. An agent just stopped takes a moment to unload, and
# can't be loaded until it has.
load() {
  local domain err i
  domain="gui/$(id -u)"
  launchctl bootout "$domain/$label" 2>/dev/null || true
  for ((i = 0; i < 50; i++)); do
    err=$(launchctl bootstrap "$domain" "$plist" 2>&1) && return 0
    sleep 0.2
  done
  echo "couldn't start $label: $err" >&2
  echo "start it with: launchctl bootstrap $domain $plist" >&2
  return 1
}

need_xf() {
  [ -n "$xf_bin" ] || { echo "xf isn't on PATH: install it first (README, 'Install')" >&2; exit 1; }
}

case "$cmd" in
  install)
    need_xf
    mkdir -p ~/Library/LaunchAgents ~/Library/Logs
    make_plist > "$plist"
    plutil -lint "$plist" >/dev/null
    load # afresh, so a changed port or path takes effect
    echo "xf web runs on http://127.0.0.1:$port (log: $log)"
    ;;
  restart)
    [ -f "$plist" ] || { echo "$label isn't installed: $(basename "$0") install" >&2; exit 1; }
    load
    ;;
  uninstall)
    launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
    rm -f "$plist"
    echo "removed $label"
    ;;
  print)
    need_xf
    make_plist
    ;;
  *)
    echo "usage: $(basename "$0") install [port] | restart | uninstall | print [port]" >&2
    exit 2
    ;;
esac
