#!/bin/bash

echo "🔧 Testing MySQL MCP Agent..."

# Set MySQL environment variables if not already set
export MYSQL_HOST=${MYSQL_HOST:-localhost}
export MYSQL_PORT=${MYSQL_PORT:-3306}
export MYSQL_USER=${MYSQL_USER:-root}
export MYSQL_PASSWORD=${MYSQL_PASSWORD:-my-secret-pw}

echo "📋 MySQL Configuration:"
echo "  Host: $MYSQL_HOST"
echo "  Port: $MYSQL_PORT"
echo "  User: $MYSQL_USER"
echo "  Password: [HIDDEN]"
echo ""

# Test if MySQL connection works first
echo "🔍 Testing MySQL connection..."
cd ../
go run main.go &
MCP_PID=$!

# Give it time to start
sleep 3

# Send a test request
echo '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_databases","arguments":{}}}' | nc -q 1 localhost 8080 2>/dev/null || echo "Direct connection test failed, trying with agent..."

# Kill the MCP server
kill $MCP_PID 2>/dev/null

echo ""
echo "🚀 Starting Agent..."
cd agent/
go run main.go "show databases"