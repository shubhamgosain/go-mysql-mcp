package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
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

// Ollama API structures
type OllamaRequest struct {
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	Stream bool   `json:"stream"`
}

type OllamaResponse struct {
	Response string `json:"response"`
	Done     bool   `json:"done"`
}

// AI Agent that uses the MCP MySQL server with Ollama integration
type MySQLAgent struct {
	mcpProcess   *exec.Cmd
	mcpStdin     io.WriteCloser
	mcpStdout    io.ReadCloser
	mcpStderr    io.ReadCloser
	requestID    int
	knownDBs     []string
	knownTables  map[string][]string
	knownSchemas map[string]map[string]string // db.table -> column info
	ollamaModel  string
	ollamaURL    string
}

// Agent response structure
type AgentResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    string `json:"data,omitempty"`
	Error   string `json:"error,omitempty"`
}

// NewMySQLAgent creates a new AI agent with Ollama integration
func NewMySQLAgent() *MySQLAgent {
	agent := &MySQLAgent{
		requestID:    0,
		knownTables:  make(map[string][]string),
		knownSchemas: make(map[string]map[string]string),
		ollamaURL:    "http://localhost:11434/api/generate",
	}

	// Set default model with intelligent fallback
	agent.ollamaModel = agent.getDefaultModel()

	return agent
}

// Get the best available default model
func (a *MySQLAgent) getDefaultModel() string {
	// List of preferred models in order of preference
	preferredModels := []string{
		"gemma2:4b",          // Your downloaded model
		"gemma2:2b",          // Lightweight alternative
		"llama3.2:3b",        // Good general model
		"llama3.2:1b",        // Very lightweight
		"qwen2.5-coder:7b",   // Good for SQL/code
		"qwen2.5-coder:1.5b", // Lightweight coder
		"phi3:3.8b",          // Microsoft's efficient model
		"gemma2:9b",          // More powerful
		"llama3.1:8b",        // Solid choice
	}

	// Try to get available models from Ollama
	availableModels := a.getAvailableModels()

	// If Ollama is not available, return empty string to disable AI mode
	if len(availableModels) == 0 {
		log.Printf("Ollama not available - using pattern matching mode")
		return ""
	}

	// Find the first preferred model that's available
	for _, preferred := range preferredModels {
		for _, available := range availableModels {
			if strings.Contains(available, strings.Split(preferred, ":")[0]) {
				log.Printf("Selected default model: %s", preferred)
				return preferred
			}
		}
	}

	// If no preferred models are available, use the first available model
	if len(availableModels) > 0 {
		log.Printf("Using first available model: %s", availableModels[0])
		return availableModels[0]
	}

	// Ultimate fallback - empty string means no Ollama
	log.Printf("No valid models found - using pattern matching mode")
	return ""
}

// Get list of available Ollama models with better error handling
func (a *MySQLAgent) getAvailableModels() []string {
	// First check if Ollama is running
	resp, err := http.Get("http://localhost:11434/api/tags")
	if err != nil {
		log.Printf("Ollama not accessible (may not be running): %v", err)
		log.Printf("Falling back to pattern matching mode")
		return []string{}
	}
	defer resp.Body.Close()

	// Check for 404 or other HTTP errors
	if resp.StatusCode != http.StatusOK {
		log.Printf("Ollama API returned status %d (endpoint may not exist)", resp.StatusCode)
		log.Printf("Falling back to pattern matching mode")
		return []string{}
	}

	var result struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		log.Printf("Failed to parse Ollama models response: %v", err)
		log.Printf("Falling back to pattern matching mode")
		return []string{}
	}

	var models []string
	for _, model := range result.Models {
		models = append(models, model.Name)
	}

	log.Printf("Found %d Ollama models: %v", len(models), models)
	return models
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

// Create a table
func (a *MySQLAgent) CreateTable(database, tableName string, columns []map[string]interface{}) (string, error) {
	// Convert columns to interface{} slice
	columnsInterface := make([]interface{}, len(columns))
	for i, col := range columns {
		columnsInterface[i] = col
	}

	response, err := a.sendMCPRequest("tools/call", map[string]interface{}{
		"name": "create_table",
		"arguments": map[string]interface{}{
			"database":   database,
			"table_name": tableName,
			"columns":    columnsInterface,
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

// Execute DDL statement
func (a *MySQLAgent) ExecuteDDL(database, statement string) (string, error) {
	response, err := a.sendMCPRequest("tools/call", map[string]interface{}{
		"name": "execute_ddl",
		"arguments": map[string]interface{}{
			"database":  database,
			"statement": statement,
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

// Call Ollama API for AI processing with better error handling
func (a *MySQLAgent) callOllama(prompt string) (string, error) {
	// Check if Ollama is running first
	if !a.isOllamaRunning() {
		return "", fmt.Errorf("ollama is not running - start it with 'ollama serve'")
	}

	reqBody := OllamaRequest{
		Model:  a.ollamaModel,
		Prompt: prompt,
		Stream: false,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("failed to marshal ollama request: %w", err)
	}

	resp, err := http.Post(a.ollamaURL, "application/json", bytes.NewBuffer(jsonBody))
	if err != nil {
		return "", fmt.Errorf("failed to call ollama API: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return "", fmt.Errorf("ollama API endpoint not found - check if ollama is properly installed and running")
	}

	if resp.StatusCode != http.StatusOK {
		bodyBytes, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("ollama returned status %d: %s", resp.StatusCode, string(bodyBytes))
	}

	var ollamaResp OllamaResponse
	if err := json.NewDecoder(resp.Body).Decode(&ollamaResp); err != nil {
		return "", fmt.Errorf("failed to decode ollama response: %w", err)
	}

	return strings.TrimSpace(ollamaResp.Response), nil
}

// Check if Ollama is running and accessible
func (a *MySQLAgent) isOllamaRunning() bool {
	resp, err := http.Get("http://localhost:11434/api/tags")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Set the Ollama model to use
func (a *MySQLAgent) SetOllamaModel(model string) {
	a.ollamaModel = model
	log.Printf("Ollama model set to: %s", model)
}

// Build comprehensive database context for AI
func (a *MySQLAgent) buildDatabaseContext() string {
	if len(a.knownDBs) == 0 {
		return "No database information available yet. Please query databases first."
	}

	var context strings.Builder
	context.WriteString(fmt.Sprintf("Available databases (%d): %s\n\n", len(a.knownDBs), strings.Join(a.knownDBs, ", ")))

	// Add detailed table information for non-system databases
	for _, db := range a.knownDBs {
		if a.isSystemDatabase(db) {
			continue
		}

		context.WriteString(fmt.Sprintf("Database: %s\n", db))

		if tables, exists := a.knownTables[db]; exists && len(tables) > 0 {
			context.WriteString(fmt.Sprintf("  Tables (%d): %s\n", len(tables), strings.Join(tables, ", ")))

			// Add schema information if available
			for _, table := range tables {
				if schema, exists := a.knownSchemas[db+"."+table]; exists && len(schema) > 0 {
					context.WriteString(fmt.Sprintf("  Table %s columns: ", table))
					var columns []string
					for col := range schema {
						columns = append(columns, col)
					}
					context.WriteString(strings.Join(columns, ", ") + "\n")
				}
			}
		} else {
			context.WriteString("  Tables: Not loaded yet\n")
		}
		context.WriteString("\n")
	}

	return context.String()
}

// Check if database is a system database
func (a *MySQLAgent) isSystemDatabase(db string) bool {
	systemDBs := []string{"information_schema", "performance_schema", "mysql", "sys"}
	dbLower := strings.ToLower(db)
	for _, sysDB := range systemDBs {
		if strings.Contains(dbLower, sysDB) {
			return true
		}
	}
	return false
}

// Process query using Ollama AI - General purpose AI with database capabilities
func (a *MySQLAgent) processQueryWithOllama(ctx context.Context, userQuery string) (*AgentResponse, error) {
	// Build comprehensive context for the AI model
	dbContext := a.buildDatabaseContext()

	// Enhanced prompt that makes this a general AI assistant with database tools
	prompt := fmt.Sprintf(`You are a highly capable general-purpose AI assistant with expertise across ALL domains:
- Mathematics, physics, chemistry, and all sciences
- Weather, geography, history, and current events
- Programming, algorithms, computer science, and technology
- Philosophy, literature, art, and culture
- Health, fitness, cooking, and daily life
- AND you have special database management capabilities

You can answer ANY question about ANYTHING. You are NOT limited to database topics.

DATABASE CONTEXT (available if needed):
%s

USER QUERY: "%s"

**RESPONSE INSTRUCTIONS:**

1. For GENERAL QUESTIONS (non-database): Start with "ANSWER:"
   - Math problems: "ANSWER: 123 × 456 = 56,088"
   - Weather: "ANSWER: I don't have real-time data, but typical weather in..."
   - Knowledge: "ANSWER: Quantum mechanics is..."
   - Programming help: "ANSWER: Here's how to implement..."
   - ANY other topic: "ANSWER: [your response]"

2. For DATABASE OPERATIONS: Use action keywords:
   - LIST_DATABASES
   - LIST_TABLES:<database_name>
   - DESCRIBE_TABLE:<database_name>.<table_name>
   - EXECUTE_QUERY:<database_name>:<sql_query>
   - CREATE_TABLE_SQL:<database_name>:<full_sql>
   - EXECUTE_DDL:<database_name>:<ddl_statement>

**EXAMPLES:**

Q: "What's 2+2?"
A: ANSWER: 2 + 2 = 4

Q: "Explain black holes"
A: ANSWER: Black holes are regions of spacetime where gravity is so strong...

Q: "Write a Python function to sort a list"
A: ANSWER: Here's a Python function: def sort_list(lst): return sorted(lst)

Q: "Show databases"
A: LIST_DATABASES

Q: "Create a users table"
A: CREATE_TABLE_SQL:mydb:CREATE TABLE users (id INT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(255))

You're a helpful AI assistant. Answer ANY question!`, dbContext, userQuery)

	aiResponse, err := a.callOllama(prompt)
	if err != nil {
		log.Printf("Ollama error, falling back to pattern matching: %v", err)
		return a.fallbackPatternMatching(ctx, userQuery)
	}

	log.Printf("🤖 AI Response: %s", aiResponse)
	return a.executeEnhancedAIResponse(aiResponse)
}

// Execute the enhanced AI response - handles both actions and explanations
func (a *MySQLAgent) executeEnhancedAIResponse(aiResponse string) (*AgentResponse, error) {
	aiResponse = strings.TrimSpace(aiResponse)

	previewLen := 100
	if len(aiResponse) < previewLen {
		previewLen = len(aiResponse)
	}
	log.Printf("📝 Executing AI response (first %d chars): %s", previewLen, aiResponse[:previewLen])

	// Handle general answers (non-database queries)
	if strings.HasPrefix(aiResponse, "ANSWER:") {
		answer := strings.TrimSpace(strings.TrimPrefix(aiResponse, "ANSWER:"))
		return &AgentResponse{
			Success: true,
			Message: answer,
		}, nil
	}

	// Handle explanatory responses (educational content, help, etc.)
	if strings.HasPrefix(aiResponse, "EXPLAIN:") {
		explanation := strings.TrimSpace(strings.TrimPrefix(aiResponse, "EXPLAIN:"))
		return &AgentResponse{
			Success: true,
			Message: explanation,
		}, nil
	}

	// Handle standard database operations
	if strings.HasPrefix(aiResponse, "LIST_DATABASES") {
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

	if strings.HasPrefix(aiResponse, "LIST_TABLES:") {
		dbName := strings.TrimSpace(strings.TrimPrefix(aiResponse, "LIST_TABLES:"))
		tables, err := a.ListTables(dbName)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Found %d tables in database '%s'", len(tables), dbName),
			Data:    strings.Join(tables, ", "),
		}, nil
	}

	if strings.HasPrefix(aiResponse, "DESCRIBE_TABLE:") {
		tableSpec := strings.TrimSpace(strings.TrimPrefix(aiResponse, "DESCRIBE_TABLE:"))
		parts := strings.Split(tableSpec, ".")
		if len(parts) != 2 {
			return &AgentResponse{Success: false, Error: "Invalid table format, expected database.table"}, nil
		}
		description, err := a.DescribeTable(parts[0], parts[1])
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Table structure for %s.%s", parts[0], parts[1]),
			Data:    description,
		}, nil
	}

	if strings.HasPrefix(aiResponse, "EXECUTE_QUERY:") {
		queryPart := strings.TrimSpace(strings.TrimPrefix(aiResponse, "EXECUTE_QUERY:"))
		colonIndex := strings.Index(queryPart, ":")
		if colonIndex == -1 {
			return &AgentResponse{Success: false, Error: "Invalid query format, expected database:query"}, nil
		}

		dbName := strings.TrimSpace(queryPart[:colonIndex])
		sqlQuery := strings.TrimSpace(queryPart[colonIndex+1:])

		// Execute with higher limit for more comprehensive results
		result, err := a.ExecuteQuery(dbName, sqlQuery, 50)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Query executed on database '%s': %s", dbName, sqlQuery),
			Data:    result,
		}, nil
	}

	if strings.HasPrefix(aiResponse, "COUNT_RECORDS:") {
		tableSpec := strings.TrimSpace(strings.TrimPrefix(aiResponse, "COUNT_RECORDS:"))
		parts := strings.Split(tableSpec, ".")
		if len(parts) != 2 {
			return &AgentResponse{Success: false, Error: "Invalid table format, expected database.table"}, nil
		}
		query := fmt.Sprintf("SELECT COUNT(*) as total FROM %s", parts[1])
		result, err := a.ExecuteQuery(parts[0], query, 1)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Record count for %s.%s", parts[0], parts[1]),
			Data:    result,
		}, nil
	}

	if strings.HasPrefix(aiResponse, "CREATE_TABLE:") {
		parts := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(aiResponse, "CREATE_TABLE:")), ":", 3)
		if len(parts) != 3 {
			return &AgentResponse{Success: false, Error: "Invalid CREATE_TABLE format, expected database:table_name:columns_json"}, nil
		}

		database := strings.TrimSpace(parts[0])
		tableName := strings.TrimSpace(parts[1])
		columnsJSON := strings.TrimSpace(parts[2])

		// Parse the JSON column definitions
		var columns []map[string]interface{}
		if err := json.Unmarshal([]byte(columnsJSON), &columns); err != nil {
			return &AgentResponse{Success: false, Error: fmt.Sprintf("Invalid column JSON: %v", err)}, nil
		}

		result, err := a.CreateTable(database, tableName, columns)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: fmt.Sprintf("Table '%s' created in database '%s'", tableName, database),
			Data:    result,
		}, nil
	}

	if strings.HasPrefix(aiResponse, "CREATE_TABLE_SQL:") {
		parts := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(aiResponse, "CREATE_TABLE_SQL:")), ":", 2)
		if len(parts) != 2 {
			return &AgentResponse{Success: false, Error: "Invalid CREATE_TABLE_SQL format, expected database:create_table_statement"}, nil
		}

		database := strings.TrimSpace(parts[0])
		createSQL := strings.TrimSpace(parts[1])

		result, err := a.ExecuteDDL(database, createSQL)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: "Table created successfully using SQL",
			Data:    result,
		}, nil
	}

	if strings.HasPrefix(aiResponse, "EXECUTE_DDL:") {
		parts := strings.SplitN(strings.TrimSpace(strings.TrimPrefix(aiResponse, "EXECUTE_DDL:")), ":", 2)
		if len(parts) != 2 {
			return &AgentResponse{Success: false, Error: "Invalid EXECUTE_DDL format, expected database:ddl_statement"}, nil
		}

		database := strings.TrimSpace(parts[0])
		statement := strings.TrimSpace(parts[1])

		result, err := a.ExecuteDDL(database, statement)
		if err != nil {
			return &AgentResponse{Success: false, Error: err.Error()}, nil
		}
		return &AgentResponse{
			Success: true,
			Message: "DDL statement executed successfully",
			Data:    result,
		}, nil
	}

	// If the AI response doesn't match expected formats, treat it as an explanation
	return &AgentResponse{
		Success: true,
		Message: aiResponse,
	}, nil
}

// Fallback to pattern matching if Ollama fails
func (a *MySQLAgent) fallbackPatternMatching(ctx context.Context, userQuery string) (*AgentResponse, error) {
	originalQuery := userQuery
	userQuery = strings.ToLower(userQuery)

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
		return a.handleListTables(userQuery)
	}

	// 3. List/select users or other data
	if matched, _ := regexp.MatchString(`(list|show|select|get).*(user|customer|product|order)`, userQuery); matched {
		return a.handleDataQuery(originalQuery)
	}

	// 4. Count queries
	if matched, _ := regexp.MatchString(`(count|how many|number of)`, userQuery); matched {
		return a.handleCountQuery(userQuery)
	}

	// 5. Describe/structure queries
	if matched, _ := regexp.MatchString(`(describe|structure|schema|column)`, userQuery); matched {
		return a.handleDescribeQuery(userQuery)
	}

	return &AgentResponse{
		Success: false,
		Message: "I couldn't understand your query. Try asking me to:\n" +
			"- Show databases\n" +
			"- List tables in [database]\n" +
			"- Describe [table] structure\n" +
			"- Select data from [table]\n" +
			"- Count records in [table]\n" +
			"\nNote: Ollama AI is not available - using basic pattern matching.",
	}, nil
}

// Handle list tables queries in fallback mode
func (a *MySQLAgent) handleListTables(userQuery string) (*AgentResponse, error) {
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

	return &AgentResponse{
		Success: false,
		Message: "Please specify which database to list tables from",
	}, nil
}

// Handle data queries like "list all users" in fallback mode
func (a *MySQLAgent) handleDataQuery(userQuery string) (*AgentResponse, error) {
	var targetDB, targetTable string

	// Try to identify table from common patterns
	if strings.Contains(userQuery, "user") {
		targetTable = "users"
	} else if strings.Contains(userQuery, "customer") {
		targetTable = "customers"
	} else if strings.Contains(userQuery, "product") {
		targetTable = "products"
	} else if strings.Contains(userQuery, "order") {
		targetTable = "orders"
	}

	// Find database
	for _, db := range a.knownDBs {
		if strings.Contains(strings.ToLower(userQuery), strings.ToLower(db)) {
			targetDB = db
			break
		}
	}

	// Use first non-system database if none specified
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

	if targetDB != "" && targetTable != "" {
		// Verify table exists
		if _, exists := a.knownTables[targetDB]; !exists {
			a.ListTables(targetDB)
		}

		if tables, exists := a.knownTables[targetDB]; exists {
			tableExists := false
			for _, table := range tables {
				if strings.ToLower(table) == strings.ToLower(targetTable) {
					targetTable = table // Use exact case
					tableExists = true
					break
				}
			}

			if tableExists {
				query := fmt.Sprintf("SELECT * FROM %s", targetTable)
				result, err := a.ExecuteQuery(targetDB, query, 10)
				if err != nil {
					return &AgentResponse{Success: false, Error: err.Error()}, nil
				}
				return &AgentResponse{
					Success: true,
					Message: fmt.Sprintf("Data from %s.%s", targetDB, targetTable),
					Data:    result,
				}, nil
			}
		}
	}

	return &AgentResponse{
		Success: false,
		Message: fmt.Sprintf("Could not find table. Available databases: %s", strings.Join(a.knownDBs, ", ")),
	}, nil
}

// Handle describe queries in fallback mode
func (a *MySQLAgent) handleDescribeQuery(userQuery string) (*AgentResponse, error) {
	// This uses the existing handleSelectQuery logic but for describe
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

	return &AgentResponse{
		Success: false,
		Message: "Please specify which table to describe",
	}, nil
}

// AI-powered natural language query processing with Ollama
func (a *MySQLAgent) ProcessNaturalLanguageQuery(ctx context.Context, userQuery string) (*AgentResponse, error) {
	originalQuery := userQuery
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

	// Try using Ollama for intelligent processing
	if a.ollamaModel != "" {
		return a.processQueryWithOllama(ctx, originalQuery)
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
	fmt.Println("🚀 Starting General-Purpose AI Assistant with MySQL Integration...")

	// Create and initialize the agent (automatically selects best available model)
	agent := NewMySQLAgent()

	fmt.Printf("🧠 Using AI model: %s\n", agent.ollamaModel) // Start the MCP server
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

// Enhanced interactive mode with Ollama integration
func startInteractiveMode(agent *MySQLAgent) {
	fmt.Println("🤖 General-Purpose AI Assistant with MySQL Database Access")
	fmt.Printf("🧠 AI Model: %s (auto-selected)\n", agent.ollamaModel)

	if agent.ollamaModel != "" {
		fmt.Println("\n✨ I'm a GENERAL AI ASSISTANT - I can help with ANYTHING!")

		fmt.Println("\n🌍 General Capabilities:")
		fmt.Println("  - Mathematics: 'Calculate 1234 * 5678' or 'Solve quadratic equations'")
		fmt.Println("  - Science: 'Explain how photosynthesis works'")
		fmt.Println("  - Weather: 'What's typical weather in Tokyo in spring?'")
		fmt.Println("  - Programming: 'Write a Python function to reverse a string'")
		fmt.Println("  - History: 'Tell me about the Roman Empire'")
		fmt.Println("  - Cooking: 'How do I make chocolate chip cookies?'")
		fmt.Println("  - ANY topic: Ask me anything!")

		fmt.Println("\n🗄️ Database Operations:")
		fmt.Println("  - What databases do you have?")
		fmt.Println("  - Show me tables in myapp database")
		fmt.Println("  - Describe the users table structure")
		fmt.Println("  - Find all users with age greater than 25")
		fmt.Println("  - Create a products table with name and price")
		fmt.Println("  - How many records are in the orders table?")

		fmt.Println("\n🎓 Educational Questions:")
		fmt.Println("  - Explain quantum computing")
		fmt.Println("  - What's the difference between INNER and LEFT JOIN?")
		fmt.Println("  - How do black holes form?")
		fmt.Println("  - Best practices for REST API design")
	} else {
		fmt.Println("\n⚠️  Ollama AI not available - using pattern matching mode")
		fmt.Println("Basic database operations available:")
		fmt.Println("  - Show databases")
		fmt.Println("  - List tables in [database]")
		fmt.Println("  - Describe [table] structure")
		fmt.Println("  - Count records in [table]")
	}

	fmt.Println("\nCommands:")
	fmt.Println("  - 'model <name>' to switch Ollama model")
	fmt.Println("  - 'exit' to quit")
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

		// Handle model switching
		if strings.HasPrefix(strings.ToLower(input), "model ") {
			newModel := strings.TrimSpace(input[6:])
			if newModel != "" {
				agent.SetOllamaModel(newModel)
				fmt.Printf("✅ Switched to model: %s\n\n", newModel)
			}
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
