#!/bin/bash

echo "🚀 Testing MySQL AI Agent with Ollama..."

cd "$(dirname "$0")/agent"

# Check if Ollama is running
echo "📡 Checking Ollama status..."
if ! curl -s http://localhost:11434/api/tags > /dev/null 2>&1; then
    echo "❌ Ollama is not running. Please start it first:"
    echo "   1. Open Terminal"
    echo "   2. Run: ollama serve"
    echo "   3. In another terminal, run this script again"
    exit 1
fi

echo "✅ Ollama is running!"

# Check available models
echo "🔍 Available Ollama models:"
curl -s http://localhost:11434/api/tags | grep -o '"name":"[^"]*"' | cut -d'"' -f4 2>/dev/null || echo "Models not found or curl/parsing failed"

# Build the agent
echo "🔨 Building MySQL AI Agent..."
if ! go build -o mysql-ai-agent main.go; then
    echo "❌ Failed to build agent"
    exit 1
fi

echo "✅ Agent built successfully!"

# Check if MCP server binary exists in parent directory
if [ ! -f "../mcp-mysql-server" ]; then
    echo "🔨 Building MCP MySQL server..."
    cd ..
    if ! go build -o mcp-mysql-server main.go; then
        echo "❌ Failed to build MCP server"
        exit 1
    fi
    cd agent
    echo "✅ MCP server built successfully!"
fi

echo ""
echo "🎯 Everything is ready! You can now:"
echo "   1. Run the agent: ./mysql-ai-agent"
echo "   2. Or test with a query: ./mysql-ai-agent 'show me all databases'"
echo ""
echo "💡 Make sure your MySQL server is running with the correct credentials:"
echo "   export MYSQL_HOST=localhost"
echo "   export MYSQL_PORT=3306"
echo "   export MYSQL_USER=root"
echo "   export MYSQL_PASSWORD=your_password"
echo ""
echo "🧠 Available Ollama models you can use:"
echo "   - gemma2:2b (fast, lightweight)"
echo "   - gemma2:4b (better understanding, more resources)"
echo "   - llama3.2 (good for general tasks)"
echo ""
echo "Switch models during conversation by typing: model gemma2:4b"