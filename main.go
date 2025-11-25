package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	_ "github.com/go-sql-driver/mysql"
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

type MCPTool struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description"`
	InputSchema map[string]interface{} `json:"inputSchema"`
}

type MCPToolCall struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments"`
}

type MCPToolResult struct {
	Content []MCPContent `json:"content"`
	IsError bool         `json:"isError"`
}

type MCPContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// MySQL Server
type MySQLServer struct {
	db *sql.DB
}

func NewMySQLServer(dsn string) (*MySQLServer, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	if err := db.Ping(); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	return &MySQLServer{db: db}, nil
}

func (s *MySQLServer) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// MCP Server
type MCPServer struct {
	mysql *MySQLServer
}

func NewMCPServer(mysql *MySQLServer) *MCPServer {
	return &MCPServer{mysql: mysql}
}

func (s *MCPServer) GetTools() []MCPTool {
	return []MCPTool{
		{
			Name:        "list_databases",
			Description: "List all databases in the MySQL server",
			InputSchema: map[string]interface{}{
				"type":       "object",
				"properties": map[string]interface{}{},
			},
		},
		{
			Name:        "list_tables",
			Description: "List all tables in a specific database",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"database": map[string]interface{}{
						"type":        "string",
						"description": "Name of the database to list tables from",
					},
				},
				"required": []string{"database"},
			},
		},
		{
			Name:        "describe_table",
			Description: "Get the schema/structure of a specific table",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"database": map[string]interface{}{
						"type":        "string",
						"description": "Name of the database",
					},
					"table": map[string]interface{}{
						"type":        "string",
						"description": "Name of the table to describe",
					},
				},
				"required": []string{"database", "table"},
			},
		},
		{
			Name:        "execute_query",
			Description: "Execute a SELECT query on the MySQL database",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"database": map[string]interface{}{
						"type":        "string",
						"description": "Name of the database to query",
					},
					"query": map[string]interface{}{
						"type":        "string",
						"description": "SELECT query to execute (only SELECT statements allowed)",
					},
					"limit": map[string]interface{}{
						"type":        "integer",
						"description": "Maximum number of rows to return (default: 100)",
						"default":     100,
					},
				},
				"required": []string{"database", "query"},
			},
		},
		{
			Name:        "create_table",
			Description: "Create a new table in the database",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"database": map[string]interface{}{
						"type":        "string",
						"description": "Name of the database",
					},
					"table_name": map[string]interface{}{
						"type":        "string",
						"description": "Name of the table to create",
					},
					"columns": map[string]interface{}{
						"type":        "array",
						"description": "Array of column definitions",
						"items": map[string]interface{}{
							"type": "object",
							"properties": map[string]interface{}{
								"name": map[string]interface{}{
									"type":        "string",
									"description": "Column name",
								},
								"type": map[string]interface{}{
									"type":        "string",
									"description": "Column data type (e.g., VARCHAR(255), INT, TEXT, etc.)",
								},
								"constraints": map[string]interface{}{
									"type":        "array",
									"description": "Column constraints (e.g., NOT NULL, PRIMARY KEY, AUTO_INCREMENT)",
									"items": map[string]interface{}{
										"type": "string",
									},
								},
							},
							"required": []string{"name", "type"},
						},
					},
				},
				"required": []string{"database", "table_name", "columns"},
			},
		},
		{
			Name:        "execute_ddl",
			Description: "Execute DDL statements (CREATE, ALTER, DROP) safely",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"database": map[string]interface{}{
						"type":        "string",
						"description": "Name of the database",
					},
					"statement": map[string]interface{}{
						"type":        "string",
						"description": "DDL statement to execute (CREATE, ALTER, DROP)",
					},
				},
				"required": []string{"database", "statement"},
			},
		},
	}
}

func (s *MCPServer) ListDatabases(ctx context.Context) (MCPToolResult, error) {
	rows, err := s.mysql.db.QueryContext(ctx, "SHOW DATABASES")
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}
	defer rows.Close()

	var databases []string
	for rows.Next() {
		var db string
		if err := rows.Scan(&db); err != nil {
			return MCPToolResult{IsError: true}, err
		}
		databases = append(databases, db)
	}

	result := fmt.Sprintf("Databases found: %d\n\n", len(databases))
	for i, db := range databases {
		result += fmt.Sprintf("%d. %s\n", i+1, db)
	}

	return MCPToolResult{
		Content: []MCPContent{{Type: "text", Text: result}},
		IsError: false,
	}, nil
}

func (s *MCPServer) ListTables(ctx context.Context, database string) (MCPToolResult, error) {
	// Sanitize database identifier (remove backticks, semicolons, whitespace)
	sanitizedDB := sanitizeIdentifier(database)
	if sanitizedDB == "" {
		return MCPToolResult{IsError: true}, fmt.Errorf("invalid or empty database name")
	}

	// Switch to the target database to avoid case / collation surprises
	if _, err := s.mysql.db.ExecContext(ctx, fmt.Sprintf("USE `%s`", sanitizedDB)); err != nil {
		return MCPToolResult{IsError: true}, fmt.Errorf("failed to select database '%s': %w", sanitizedDB, err)
	}

	// Primary approach: SHOW TABLES (works even if information_schema filtering had issues)
	showRows, err := s.mysql.db.QueryContext(ctx, "SHOW TABLES")
	if err != nil {
		return MCPToolResult{IsError: true}, fmt.Errorf("SHOW TABLES failed for '%s': %w", sanitizedDB, err)
	}
	defer showRows.Close()

	var tables []string
	for showRows.Next() {
		var table string
		if err := showRows.Scan(&table); err != nil {
			return MCPToolResult{IsError: true}, err
		}
		tables = append(tables, table)
	}

	// Fallback: if no tables found, also try information_schema (could be empty legitimately)
	if len(tables) == 0 {
		query := fmt.Sprintf("SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = '%s'", sanitizedDB)
		infoRows, err := s.mysql.db.QueryContext(ctx, query)
		if err == nil {
			defer infoRows.Close()
			for infoRows.Next() {
				var table string
				if err := infoRows.Scan(&table); err == nil {
					// Avoid duplicates, though list is empty here
					tables = append(tables, table)
				}
			}
		}
	}

	result := fmt.Sprintf("Tables in database '%s': %d\n\n", sanitizedDB, len(tables))
	for i, table := range tables {
		result += fmt.Sprintf("%d. %s\n", i+1, table)
	}
	if len(tables) == 0 {
		result += "(No tables found or user has insufficient privileges)\n"
	}

	return MCPToolResult{
		Content: []MCPContent{{Type: "text", Text: result}},
		IsError: false,
	}, nil
}

func (s *MCPServer) DescribeTable(ctx context.Context, database, table string) (MCPToolResult, error) {
	query := fmt.Sprintf("DESCRIBE `%s`.`%s`", database, table)
	rows, err := s.mysql.db.QueryContext(ctx, query)
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}
	defer rows.Close()

	result := fmt.Sprintf("Table structure for '%s.%s':\n\n", database, table)
	result += "| Field | Type | Null | Key | Default | Extra |\n"
	result += "|-------|------|------|-----|---------|-------|\n"

	for rows.Next() {
		var field, dataType, null, key, defaultVal, extra sql.NullString
		if err := rows.Scan(&field, &dataType, &null, &key, &defaultVal, &extra); err != nil {
			return MCPToolResult{IsError: true}, err
		}

		result += fmt.Sprintf("| %s | %s | %s | %s | %s | %s |\n",
			nullStringToString(field),
			nullStringToString(dataType),
			nullStringToString(null),
			nullStringToString(key),
			nullStringToString(defaultVal),
			nullStringToString(extra))
	}

	return MCPToolResult{
		Content: []MCPContent{{Type: "text", Text: result}},
		IsError: false,
	}, nil
}

func (s *MCPServer) ExecuteQuery(ctx context.Context, database, query string, limit int) (MCPToolResult, error) {
	// Security check: only allow SELECT statements
	queryUpper := strings.ToUpper(strings.TrimSpace(query))
	if !strings.HasPrefix(queryUpper, "SELECT") {
		return MCPToolResult{IsError: true}, fmt.Errorf("only SELECT queries are allowed")
	}

	// Use the specified database
	_, err := s.mysql.db.ExecContext(ctx, fmt.Sprintf("USE `%s`", database))
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}

	// Add LIMIT if not present
	if !strings.Contains(queryUpper, "LIMIT") {
		query += fmt.Sprintf(" LIMIT %d", limit)
	}

	rows, err := s.mysql.db.QueryContext(ctx, query)
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}

	result := fmt.Sprintf("Query Results:\n\n")
	result += "| " + strings.Join(columns, " | ") + " |\n"
	result += "|" + strings.Repeat("---|", len(columns)) + "\n"

	values := make([]interface{}, len(columns))
	valuePtrs := make([]interface{}, len(columns))
	for i := range values {
		valuePtrs[i] = &values[i]
	}

	rowCount := 0
	for rows.Next() {
		err := rows.Scan(valuePtrs...)
		if err != nil {
			return MCPToolResult{IsError: true}, err
		}

		var row []string
		for _, value := range values {
			if value == nil {
				row = append(row, "NULL")
			} else {
				row = append(row, fmt.Sprintf("%v", value))
			}
		}

		result += "| " + strings.Join(row, " | ") + " |\n"
		rowCount++
	}

	result += fmt.Sprintf("\nRows returned: %d\n", rowCount)

	return MCPToolResult{
		Content: []MCPContent{{Type: "text", Text: result}},
		IsError: false,
	}, nil
}

func (s *MCPServer) CreateTable(ctx context.Context, database, tableName string, columns []interface{}) (MCPToolResult, error) {
	// Use the specified database
	_, err := s.mysql.db.ExecContext(ctx, fmt.Sprintf("USE `%s`", database))
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}

	// Build CREATE TABLE statement
	var columnDefs []string
	for _, col := range columns {
		colMap, ok := col.(map[string]interface{})
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("invalid column definition")
		}

		name, ok := colMap["name"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("column name is required")
		}

		dataType, ok := colMap["type"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("column type is required")
		}

		columnDef := fmt.Sprintf("`%s` %s", name, dataType)

		// Add constraints if specified
		if constraints, exists := colMap["constraints"]; exists {
			if constraintList, ok := constraints.([]interface{}); ok {
				for _, constraint := range constraintList {
					if constraintStr, ok := constraint.(string); ok {
						columnDef += " " + constraintStr
					}
				}
			}
		}

		columnDefs = append(columnDefs, columnDef)
	}

	createSQL := fmt.Sprintf("CREATE TABLE `%s` (%s)", tableName, strings.Join(columnDefs, ", "))

	_, err = s.mysql.db.ExecContext(ctx, createSQL)
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}

	result := fmt.Sprintf("✅ Table '%s' created successfully in database '%s'\n\nSQL executed: %s", tableName, database, createSQL)

	return MCPToolResult{
		Content: []MCPContent{{Type: "text", Text: result}},
		IsError: false,
	}, nil
}

func (s *MCPServer) ExecuteDDL(ctx context.Context, database, statement string) (MCPToolResult, error) {
	// Security check: only allow specific DDL statements
	statementUpper := strings.ToUpper(strings.TrimSpace(statement))
	allowedStatements := []string{"CREATE", "ALTER", "DROP", "TRUNCATE"}

	allowed := false
	for _, allowedStmt := range allowedStatements {
		if strings.HasPrefix(statementUpper, allowedStmt) {
			allowed = true
			break
		}
	}

	if !allowed {
		return MCPToolResult{IsError: true}, fmt.Errorf("only DDL statements (CREATE, ALTER, DROP, TRUNCATE) are allowed")
	}

	// Dangerous statement check
	if strings.Contains(statementUpper, "DROP DATABASE") {
		return MCPToolResult{IsError: true}, fmt.Errorf("DROP DATABASE is not allowed for safety")
	}

	// Use the specified database
	_, err := s.mysql.db.ExecContext(ctx, fmt.Sprintf("USE `%s`", database))
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}

	// Execute the DDL statement
	result, err := s.mysql.db.ExecContext(ctx, statement)
	if err != nil {
		return MCPToolResult{IsError: true}, err
	}

	rowsAffected, _ := result.RowsAffected()

	responseText := fmt.Sprintf("✅ DDL statement executed successfully\n\nSQL: %s\nRows affected: %d", statement, rowsAffected)

	return MCPToolResult{
		Content: []MCPContent{{Type: "text", Text: responseText}},
		IsError: false,
	}, nil
}

func (s *MCPServer) HandleToolCall(ctx context.Context, call MCPToolCall) (MCPToolResult, error) {
	switch call.Name {
	case "list_databases":
		return s.ListDatabases(ctx)
	case "list_tables":
		database, ok := call.Arguments["database"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("database parameter is required")
		}
		return s.ListTables(ctx, database)
	case "describe_table":
		database, ok := call.Arguments["database"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("database parameter is required")
		}
		table, ok := call.Arguments["table"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("table parameter is required")
		}
		return s.DescribeTable(ctx, database, table)
	case "execute_query":
		database, ok := call.Arguments["database"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("database parameter is required")
		}
		query, ok := call.Arguments["query"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("query parameter is required")
		}
		limit := 100
		if l, ok := call.Arguments["limit"].(float64); ok {
			limit = int(l)
		}
		return s.ExecuteQuery(ctx, database, query, limit)
	case "create_table":
		database, ok := call.Arguments["database"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("database parameter is required")
		}
		tableName, ok := call.Arguments["table_name"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("table_name parameter is required")
		}
		columns, ok := call.Arguments["columns"].([]interface{})
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("columns parameter is required")
		}
		return s.CreateTable(ctx, database, tableName, columns)
	case "execute_ddl":
		database, ok := call.Arguments["database"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("database parameter is required")
		}
		statement, ok := call.Arguments["statement"].(string)
		if !ok {
			return MCPToolResult{IsError: true}, fmt.Errorf("statement parameter is required")
		}
		return s.ExecuteDDL(ctx, database, statement)
	default:
		return MCPToolResult{IsError: true}, fmt.Errorf("unknown tool: %s", call.Name)
	}
}

func (s *MCPServer) HandleRequest(ctx context.Context, request MCPRequest) MCPResponse {
	response := MCPResponse{
		JSONRPC: "2.0",
		ID:      request.ID,
	}

	switch request.Method {
	case "tools/list":
		response.Result = map[string]interface{}{
			"tools": s.GetTools(),
		}
	case "tools/call":
		var params struct {
			Name      string                 `json:"name"`
			Arguments map[string]interface{} `json:"arguments"`
		}

		paramsBytes, err := json.Marshal(request.Params)
		if err != nil {
			response.Error = &MCPError{Code: -32602, Message: "Invalid params"}
			return response
		}

		if err := json.Unmarshal(paramsBytes, &params); err != nil {
			response.Error = &MCPError{Code: -32602, Message: "Invalid params"}
			return response
		}

		call := MCPToolCall{
			Name:      params.Name,
			Arguments: params.Arguments,
		}

		result, err := s.HandleToolCall(ctx, call)
		if err != nil {
			response.Error = &MCPError{Code: -32603, Message: err.Error()}
			return response
		}

		response.Result = result
	default:
		response.Error = &MCPError{Code: -32601, Message: "Method not found"}
	}

	return response
}

func nullStringToString(ns sql.NullString) string {
	if ns.Valid {
		return ns.String
	}
	return "NULL"
}

// sanitizeIdentifier removes characters that could interfere with schema lookups
// and constrains the identifier to a safe subset (alphanumeric + underscore + dash).
func sanitizeIdentifier(id string) string {
	id = strings.TrimSpace(id)
	id = strings.Trim(id, "`")
	id = strings.TrimSuffix(id, ";")
	// Replace spaces with underscore for safety (SHOW DATABASES never returns spaces normally)
	id = strings.ReplaceAll(id, " ", "_")
	// Allow only [A-Za-z0-9_-.]
	filtered := make([]rune, 0, len(id))
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			filtered = append(filtered, r)
		}
	}
	return string(filtered)
}

func main() {
	// Get MySQL connection parameters from environment variables
	host := getEnv("MYSQL_HOST", "localhost")
	port := getEnv("MYSQL_PORT", "3306")
	username := getEnv("MYSQL_USER", "root")
	password := getEnv("MYSQL_PASSWORD", "my-secret-pw")

	// Build DSN
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/", username, password, host, port)

	// Initialize MySQL connection
	mysqlServer, err := NewMySQLServer(dsn)
	if err != nil {
		log.Fatalf("Failed to connect to MySQL: %v", err)
	}
	defer mysqlServer.Close()

	// Initialize MCP server
	mcpServer := NewMCPServer(mysqlServer)

	log.Println("MCP MySQL Server started successfully")
	log.Println("Connected to MySQL at", host+":"+port)
	log.Println("Available tools:")
	for _, tool := range mcpServer.GetTools() {
		log.Printf("  - %s: %s", tool.Name, tool.Description)
	}

	// Simple JSON-RPC over stdio
	decoder := json.NewDecoder(os.Stdin)
	encoder := json.NewEncoder(os.Stdout)

	for {
		var request MCPRequest
		if err := decoder.Decode(&request); err != nil {
			log.Printf("Error decoding request: %v", err)
			break
		}

		response := mcpServer.HandleRequest(context.Background(), request)

		if err := encoder.Encode(response); err != nil {
			log.Printf("Error encoding response: %v", err)
			break
		}
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}
