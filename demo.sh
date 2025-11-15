#!/bin/bash

echo "🚀 MySQL AI Agent Demo"
echo "======================"

# Check if MySQL is running
echo "📋 Checking MySQL connection..."
if ! command -v mysql &> /dev/null; then
    echo "❌ MySQL client not found. Please install MySQL."
    exit 1
fi

# Set default environment variables if not set
export MYSQL_HOST=${MYSQL_HOST:-localhost}
export MYSQL_PORT=${MYSQL_PORT:-3306}
export MYSQL_USER=${MYSQL_USER:-root}
export MYSQL_PASSWORD=${MYSQL_PASSWORD:-my-secret-pw}

echo "📊 MySQL connection settings:"
echo "  Host: $MYSQL_HOST"
echo "  Port: $MYSQL_PORT"
echo "  User: $MYSQL_USER"
echo ""

# Build the MCP server
echo "🔨 Building MCP MySQL server..."
cd "$(dirname "$0")"
go mod tidy
if ! go build -o mcp-mysql-server main.go; then
    echo "❌ Failed to build MCP server"
    exit 1
fi
echo "✅ MCP server built successfully"

# Build the AI agent
echo "🔨 Building AI Agent..."
cd agent
go mod tidy
if ! go build -o mysql-ai-agent main.go; then
    echo "❌ Failed to build AI agent"
    exit 1
fi
echo "✅ AI Agent built successfully"

echo ""
echo "🎉 Build complete! Now you can run:"
echo ""
echo "1. Start MCP server (in one terminal):"
echo "   cd $(pwd)/.."
echo "   ./mcp-mysql-server"
echo ""
echo "2. Run AI agent (in another terminal):"
echo "   cd $(pwd)"
echo "   ./mysql-ai-agent"
echo ""
echo "Or run single queries:"
echo "   ./mysql-ai-agent \"What databases do you have?\""
echo ""

# Ask if user wants to run a quick test
read -p "🤔 Would you like to run a quick test? (y/n): " -n 1 -r
echo
if [[ $REPLY =~ ^[Yy]$ ]]; then
    echo "🧪 Running quick test..."
    echo ""
    
    # Start MCP server in background
    echo "Starting MCP server..."
    cd ..
    ./mcp-mysql-server &
    MCP_PID=$!
    
    # Wait for server to start
    sleep 3
    
    # Run agent with test query
    echo "Running test query: 'What databases do you have?'"
    cd agent
    timeout 10s ./mysql-ai-agent "What databases do you have?"
    
    # Clean up
    echo ""
    echo "🧹 Cleaning up..."
    kill $MCP_PID 2>/dev/null || true
    wait $MCP_PID 2>/dev/null || true
    
    echo "✅ Test complete!"
fi