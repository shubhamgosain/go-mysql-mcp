package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"strings"
)

// Re-use the MCP protocol structures from main.go
type MCPRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type MCPResponse struct {
	JSONRPC string      `json:"jsonrpc"`
	ID      interface{} `json:"id"`
	Result  interface{} `json:"result,omitempty"`
	Error   *MCPError   `json:"error,omitempty"`
}

type MCPError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func main() {
	fmt.Println("🚀 Starting MySQL AI Agent...")

	// Create and initialize the agent
	agent := NewMySQLAgent()

	// Start the MCP server
	fmt.Println("📡 Starting MCP MySQL server...")
	if err := agent.StartMCPServer(); err != nil {
		log.Fatalf("Failed to start MCP server: %v", err)
	}
	defer agent.Stop()

	// Check if we should run in interactive mode or process a single query
	if len(os.Args) > 1 {
		// Process command line query
		query := strings.Join(os.Args[1:], " ")
		fmt.Printf("🔍 Processing query: %s\n\n", query)

		response, err := agent.ProcessNaturalLanguageQuery(context.Background(), query)
		if err != nil {
			fmt.Printf("❌ Error: %v\n", err)
			os.Exit(1)
		}

		if response.Success {
			fmt.Printf("✅ %s\n", response.Message)
			if response.Data != "" {
				fmt.Printf("\n%s\n", response.Data)
			}
		} else {
			fmt.Printf("❌ %s\n", response.Error)
			if response.Message != "" {
				fmt.Printf("\n💡 %s\n", response.Message)
			}
		}
	} else {
		// Run in interactive mode with improved input handling
		agent.StartInteractiveModeWithInput()
	}
}

// Enhanced interactive mode with better input handling
func (a *MySQLAgent) StartInteractiveModeWithInput() {
	fmt.Println("🤖 MySQL AI Agent started!")
	fmt.Println("You can ask me questions about your MySQL database in natural language.")
	fmt.Println("Examples:")
	fmt.Println("  - What databases do you have?")
	fmt.Println("  - Show me tables in myapp database")
	fmt.Println("  - Describe the users table structure")
	fmt.Println("  - Select all from users table")
	fmt.Println("  - How many records are in the orders table?")
	fmt.Println("Type 'exit' to quit.")
	fmt.Println()

	scanner := bufio.NewScanner(os.Stdin)

	for {
		fmt.Print("💬 You: ")

		if !scanner.Scan() {
			break
		}

		input := strings.TrimSpace(scanner.Text())

		if strings.ToLower(input) == "exit" {
			fmt.Println("👋 Goodbye!")
			break
		}

		if input == "" {
			continue
		}

		fmt.Print("🤖 Agent: ")
		response, err := a.ProcessNaturalLanguageQuery(context.Background(), input)
		if err != nil {
			fmt.Printf("Error: %v\n\n", err)
			continue
		}

		if response.Success {
			fmt.Printf("%s\n", response.Message)
			if response.Data != "" {
				fmt.Printf("\n%s\n", response.Data)
			}
		} else {
			fmt.Printf("❌ %s\n", response.Error)
			if response.Message != "" {
				fmt.Printf("\n💡 %s\n", response.Message)
			}
		}
		fmt.Println()
	}

	if err := scanner.Err(); err != nil {
		fmt.Printf("Error reading input: %v\n", err)
	}
}
