#!/bin/sh
# Claude Code hook: tell focus-helper this session is active. Silent; never blocks Claude.
dir=$(jq -r '.cwd // empty' 2>/dev/null)
body=$(jq -nc --arg s "Claude: $(basename "${dir:-$PWD}")" '{jsonrpc:"2.0",id:1,method:"ping",params:{subject:$s}}')
curl -s -m 2 -o /dev/null localhost:8089/mcp -d "$body" 2>/dev/null
exit 0
