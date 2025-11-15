package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// MCP Protocol structures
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

// AI Agent that uses the MCP MySQL server
type MySQLAgent struct {
	mcpProcess   *exec.Cmd
	mcpStdin     io.WriteCloser
	mcpStdout    io.ReadCloser
	mcpStderr    io.ReadCloser
	requestID    int
	knownDBs     []string
	knownTables  map[string][]string
	knownSchemas map[string]map[string]string // db.table -> column info
}

// Agent response structure
type AgentResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
	Error   string `json:"error,omitempty"`
}

// NewMySQLAgent creates a new AI agent
func NewMySQLAgent() *MySQLAgent {
	return &MySQLAgent{
		requestID:    0,
		knownTables:  make(map[string][]string),
		knownSchemas: make(map[string]map[string]string),
	}
}

// Start the MCP server process
func (a *MySQLAgent) StartMCPServer() error {
	// Start the MCP server as a subprocess
	a.mcpProcess = exec.Command("go", "run", "main.go")

	// Set working directory to the parent directory
	a.mcpProcess.Dir = ".."

	stdin, err := a.mcpProcess.StdinPipe()
	if err != nil {
		return fmt.Errorf("failed to create stdin pipe: %w", err)
	}
	a.mcpStdin = stdin

	stdout, err := a.mcpProcess.StdoutPipe()
	if err != nil {
		return fmt.Errorf("failed to create stdout pipe: %w", err)
	}
	a.mcpStdout = stdout

	stderr, err := a.mcpProcess.StderrPipe()
	if err != nil {
		return fmt.Errorf("failed to create stderr pipe: %w", err)
	}
	a.mcpStderr = stderr

	// Start monitoring stderr for debugging
	go func() {
		scanner := bufio.NewScanner(a.mcpStderr)
		for scanner.Scan() {
			log.Printf("MCP Server stderr: %s", scanner.Text())
		}
	}()

	if err := a.mcpProcess.Start(); err != nil {
		return fmt.Errorf("failed to start MCP server: %w", err)
	}

	// Give the server more time to start and check if it's still running
	time.Sleep(3 * time.Second)

	// Check if process is still running
	if a.mcpProcess.ProcessState != nil && a.mcpProcess.ProcessState.Exited() {
		return fmt.Errorf("MCP server exited immediately, check MySQL connection settings")
	}

	log.Println("MCP MySQL server started successfully")
	return nil
}

// Stop the MCP server
func (a *MySQLAgent) Stop() error {
	if a.mcpStdin != nil {
		a.mcpStdin.Close()
	}
	if a.mcpStdout != nil {
		a.mcpStdout.Close()
	}
	if a.mcpStderr != nil {
		a.mcpStderr.Close()
	}
	if a.mcpProcess != nil {
		return a.mcpProcess.Process.Kill()
	}
	return nil
}

// Send a request to the MCP server
func (a *MySQLAgent) sendMCPRequest(method string, params interface{}) (*MCPResponse, error) {
	// Check if process is still running
	if a.mcpProcess.ProcessState != nil && a.mcpProcess.ProcessState.Exited() {
		return nil, fmt.Errorf("MCP server has exited")
	}

	a.requestID++

	request := MCPRequest{
		JSONRPC: "2.0",
		ID:      a.requestID,
		Method:  method,
		Params:  params,
	}

	requestBytes, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal request: %w", err)
	}

	log.Printf("Sending MCP request: %s", string(requestBytes))

	// Send request with newline
	_, err = a.mcpStdin.Write(append(requestBytes, '\n'))
	if err != nil {
		return nil, fmt.Errorf("failed to write request: %w", err)
	}

	// Use buffered reader for better JSON parsing
	reader := bufio.NewReader(a.mcpStdout)

	// Read line by line until we get a complete JSON
	responseBytes, err := reader.ReadBytes('\n')
	if err != nil {
		return nil, fmt.Errorf("failed to read response: %w", err)
	}

	log.Printf("Received MCP response: %s", string(responseBytes))

	var response MCPResponse
	if err := json.Unmarshal(responseBytes, &response); err != nil {
		return nil, fmt.Errorf("failed to unmarshal response: %w", err)
	}

	return &response, nil
}

// List all databases
func (a *MySQLAgent) ListDatabases() ([]string, error) {
	response, err := a.sendMCPRequest("tools/call", map[string]interface{}{
		"name":      "list_databases",
		"arguments": map[string]interface{}{},
	})
	if err != nil {
		return nil, err
	}

	if response.Error != nil {
		return nil, fmt.Errorf("MCP error: %s", response.Error.Message)
	}

	// Parse the response to extract database names
	result, ok := response.Result.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected response format")
	}

	content, ok := result["content"].([]interface{})
	if !ok || len(content) == 0 {
		return nil, fmt.Errorf("no content in response")
	}

	textContent, ok := content[0].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected content format")
	}

	text, ok := textContent["text"].(string)
	if !ok {
		return nil, fmt.Errorf("no text in content")
	}

	// Extract database names from the text
	lines := strings.Split(text, "\n")
	var databases []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.Contains(line, ". ") {
			parts := strings.SplitN(line, ". ", 2)
			if len(parts) == 2 {
				databases = append(databases, parts[1])
			}
		}
	}

	a.knownDBs = databases
	return databases, nil
}

// List tables in a database
func (a *MySQLAgent) ListTables(database string) ([]string, error) {
	response, err := a.sendMCPRequest("tools/call", map[string]interface{}{
		"name": "list_tables",
		"arguments": map[string]interface{}{
			"database": database,
		},
	})
	if err != nil {
		return nil, err
	}

	if response.Error != nil {
		return nil, fmt.Errorf("MCP error: %s", response.Error.Message)
	}

	// Parse response similar to ListDatabases
	result, ok := response.Result.(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected response format")
	}

	content, ok := result["content"].([]interface{})
	if !ok || len(content) == 0 {
		return nil, fmt.Errorf("no content in response")
	}

	textContent, ok := content[0].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("unexpected content format")
	}

	text, ok := textContent["text"].(string)
	if !ok {
		return nil, fmt.Errorf("no text in content")
	}

	// Extract table names
	lines := strings.Split(text, "\n")
	var tables []string
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.Contains(line, ". ") {
			parts := strings.SplitN(line, ". ", 2)
			if len(parts) == 2 {
				tables = append(tables, parts[1])
			}
		}
	}

	a.knownTables[database] = tables
	return tables, nil
}

// Describe table structure
func (a *MySQLAgent) DescribeTable(database, table string) (string, error) {
	response, err := a.sendMCPRequest("tools/call", map[string]interface{}{
		"name": "describe_table",
		"arguments": map[string]interface{}{
			"database": database,
			"table":    table,
		},
	})
	if err != nil {
		return "", err
	}

	if response.Error != nil {
		return "", fmt.Errorf("MCP error: %s", response.Error.Message)
	}

	result, ok := response.Result.(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("unexpected response format")
	}

	content, ok := result["content"].([]interface{})
	if !ok || len(content) == 0 {
		return "", fmt.Errorf("no content in response")
	}

	textContent, ok := content[0].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("unexpected content format")
	}

	text, ok := textContent["text"].(string)
	if !ok {
		return "", fmt.Errorf("no text in content")
	}

	return text, nil
}

// Execute a query
func (a *MySQLAgent) ExecuteQuery(database, query string, limit int) (string, error) {
	response, err := a.sendMCPRequest("tools/call", map[string]interface{}{
		"name": "execute_query",
		"arguments": map[string]interface{}{
			"database": database,
			"query":    query,
			"limit":    limit,
		},
	})
	if err != nil {
		return "", err
	}

	if response.Error != nil {
		return "", fmt.Errorf("MCP error: %s", response.Error.Message)
	}

	result, ok := response.Result.(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("unexpected response format")
	}

	content, ok := result["content"].([]interface{})
	if !ok || len(content) == 0 {
		return "", fmt.Errorf("no content in response")
	}

	textContent, ok := content[0].(map[string]interface{})
	if !ok {
		return "", fmt.Errorf("unexpected content format")
	}

	text, ok := textContent["text"].(string)
	if !ok {
		return "", fmt.Errorf("no text in content")
	}

	return text, nil
}

// AI-powered natural language query processing
func (a *MySQLAgent) ProcessNaturalLanguageQuery(ctx context.Context, userQuery string) (*AgentResponse, error) {
	userQuery = strings.TrimSpace(strings.ToLower(userQuery))

	// Initialize knowledge base if needed
	if len(a.knownDBs) == 0 {
		dbs, err := a.ListDatabases()
		if err != nil {
			return &AgentResponse{
				Success: false,
				Error:   fmt.Sprintf("Failed to list databases: %v", err),
			}, nil
		}
		log.Printf("Discovered %d databases: %v", len(dbs), dbs)
	}

	// Pattern matching for different types of queries

	// 1. List databases
	if matched, _ := regexp.MatchString(`(show|list|what|get).*(database|db)`, userQuery); matched {
		dbs, err := a.ListDatabases()
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Found %d databases", len(dbs)),
			Data:    strings.Join(dbs, ", "),
		}, nil
	}

	// 2. List tables
	if matched, _ := regexp.MatchString(`(show|list|what|get).*(table)`, userQuery); matched {
		// Try to extract database name from query
		var targetDB string
		for _, db := range a.knownDBs {
			if strings.Contains(userQuery, strings.ToLower(db)) {
				targetDB = db
				break
			}
		}

		if targetDB == "" && len(a.knownDBs) > 0 {
			// Use the first non-system database
			for _, db := range a.knownDBs {
				if !strings.Contains(strings.ToLower(db), "information_schema") &&
					!strings.Contains(strings.ToLower(db), "performance_schema") &&
					!strings.Contains(strings.ToLower(db), "mysql") &&
					!strings.Contains(strings.ToLower(db), "sys") {
					targetDB = db
					break
				}
			}
		}

		if targetDB != "" {
			tables, err := a.ListTables(targetDB)
			if err != nil {
				return &AgentResponse{Success: false, Error: err.Error()}, nil
			}
			return &AgentResponse{
				Success: true,
				Message: fmt.Sprintf("Found %d tables in database '%s'", len(tables), targetDB),
				Data:    strings.Join(tables, ", "),
			}, nil
		}
	}

	// 3. Describe table structure
	if matched, _ := regexp.MatchString(`(describe|structure|schema|columns?)`, userQuery); matched {
		var targetDB, targetTable string

		// Find database and table names
		for _, db := range a.knownDBs {
			if strings.Contains(userQuery, strings.ToLower(db)) {
				targetDB = db
				break
			}
		}

		if targetDB != "" {
			if tables, exists := a.knownTables[targetDB]; exists {
				for _, table := range tables {
					if strings.Contains(userQuery, strings.ToLower(table)) {
						targetTable = table
						break
					}
				}
			}
		}

		if targetDB != "" && targetTable != "" {
			description, err := a.DescribeTable(targetDB, targetTable)
			if err != nil {
				return &AgentResponse{Success: false, Error: err.Error()}, nil
			}
			return &AgentResponse{
				Success: true,
				Message: fmt.Sprintf("Table structure for %s.%s", targetDB, targetTable),
				Data:    description,
			}, nil
		}
	}

	// 4. Execute SELECT queries
	if matched, _ := regexp.MatchString(`(select|find|get|search|query)`, userQuery); matched {
		return a.handleSelectQuery(userQuery)
	}

	// 5. Count queries
	if matched, _ := regexp.MatchString(`(count|how many|number of)`, userQuery); matched {
		return a.handleCountQuery(userQuery)
	}

	return &AgentResponse{
		Success: false,
		Message: "I couldn't understand your query. Try asking me to:\n" +
			"- Show databases\n" +
			"- List tables in [database]\n" +
			"- Describe [table] structure\n" +
			"- Select data from [table]\n" +
			"- Count records in [table]",
	}, nil
}

// Handle SELECT queries
func (a *MySQLAgent) handleSelectQuery(userQuery string) (*AgentResponse, error) {
	var targetDB, targetTable string

	// Find database and table
	for _, db := range a.knownDBs {
		if strings.Contains(userQuery, strings.ToLower(db)) {
			targetDB = db
			break
		}
	}

	if targetDB == "" && len(a.knownDBs) > 0 {
		// Use first non-system database
		for _, db := range a.knownDBs {
			if !strings.Contains(strings.ToLower(db), "information_schema") &&
				!strings.Contains(strings.ToLower(db), "performance_schema") &&
				!strings.Contains(strings.ToLower(db), "mysql") &&
				!strings.Contains(strings.ToLower(db), "sys") {
				targetDB = db
				break
			}
		}
	}

	if targetDB != "" {
		if _, exists := a.knownTables[targetDB]; !exists {
			a.ListTables(targetDB)
		}

		if tables, exists := a.knownTables[targetDB]; exists {
			for _, table := range tables {
				if strings.Contains(userQuery, strings.ToLower(table)) {
					targetTable = table
					break
				}
			}
		}
	}

	if targetDB != "" && targetTable != "" {
		// Build a SELECT query
		query := fmt.Sprintf("SELECT * FROM %s", targetTable)

		// Add simple WHERE conditions if mentioned
		if strings.Contains(userQuery, "where") || strings.Contains(userQuery, "=") {
			// This is a simplified approach - in a real AI agent, you'd use NLP
			// to extract conditions more intelligently
			whereIdx := strings.Index(userQuery, "where")
			if whereIdx != -1 {
				condition := strings.TrimSpace(userQuery[whereIdx+5:])
				query += fmt.Sprintf(" WHERE %s", condition)
			}
		}

		result, err := a.ExecuteQuery(targetDB, query, 10)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}

		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Query executed on %s.%s", targetDB, targetTable),
			Data:    result,
		}, nil
	}

	return &AgentResponse{
		Success: false,
		Message: "Please specify both database and table for the query",
	}, nil
}

// Handle COUNT queries
func (a *MySQLAgent) handleCountQuery(userQuery string) (*AgentResponse, error) {
	var targetDB, targetTable string

	// Find database and table (similar logic as handleSelectQuery)
	for _, db := range a.knownDBs {
		if strings.Contains(userQuery, strings.ToLower(db)) {
			targetDB = db
			break
		}
	}

	if targetDB == "" && len(a.knownDBs) > 0 {
		for _, db := range a.knownDBs {
			if !strings.Contains(strings.ToLower(db), "information_schema") &&
				!strings.Contains(strings.ToLower(db), "performance_schema") &&
				!strings.Contains(strings.ToLower(db), "mysql") &&
				!strings.Contains(strings.ToLower(db), "sys") {
				targetDB = db
				break
			}
		}
	}

	if targetDB != "" {
		if _, exists := a.knownTables[targetDB]; !exists {
			a.ListTables(targetDB)
		}

		if tables, exists := a.knownTables[targetDB]; exists {
			for _, table := range tables {
				if strings.Contains(userQuery, strings.ToLower(table)) {
					targetTable = table
					break
				}
			}
		}
	}

	if targetDB != "" && targetTable != "" {
		query := fmt.Sprintf("SELECT COUNT(*) as total FROM %s", targetTable)

		result, err := a.ExecuteQuery(targetDB, query, 1)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}

		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Record count for %s.%s", targetDB, targetTable),
			Data:    result,
		}, nil
	}

	return &AgentResponse{
		Success: false,
		Message: "Please specify both database and table for counting",
	}, nil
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
		// Run in interactive mode
		startInteractiveMode(agent)
	}
}

// Enhanced interactive mode with better input handling
func startInteractiveMode(agent *MySQLAgent) {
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
		response, err := agent.ProcessNaturalLanguageQuery(context.Background(), input)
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
