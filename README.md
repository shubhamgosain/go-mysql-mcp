# MySQL AI Agent

This is an AI agent built in Go that uses your MySQL MCP (Model Context Protocol) server to interact with MySQL databases through natural language queries.

## Project Structure

```
go-mysql-mcp/
├── main.go          # Your MCP MySQL server
├── go.mod           # Dependencies for MCP server
├── agent/
│   ├── main.go      # AI Agent that uses the MCP server
│   ├── go.mod       # Dependencies for the agent
│   └── README.md    # This file
└── demo.sh          # Demo script
```

## Features

The AI agent can understand natural language queries and convert them to appropriate MCP calls:

- **List Databases**: "What databases do you have?", "Show databases"
- **List Tables**: "Show me tables in myapp database", "List tables"
- **Describe Tables**: "Describe the users table structure", "What columns does users table have?"
- **Select Data**: "Select all from users table", "Find data in orders"
- **Count Records**: "How many records are in the users table?", "Count orders"

## Prerequisites

1. **MySQL Server**: Make sure you have MySQL running
2. **Environment Variables**: Set these environment variables:
   ```bash
   export MYSQL_HOST=localhost
   export MYSQL_PORT=3306
   export MYSQL_USER=root
   export MYSQL_PASSWORD=your-password
   ```

## How to Run

### 1. Start the MCP Server (Terminal 1)
```bash
cd /Users/shubhamg/play_area/Personal/AI/go-mysql-mcp
go run main.go
```

### 2. Run the AI Agent (Terminal 2)
```bash
cd /Users/shubhamg/play_area/Personal/AI/go-mysql-mcp/agent
go run main.go
```

### 3. Interactive Mode
Once started, you can ask questions in natural language:

```
🤖 MySQL AI Agent started!
💬 You: What databases do you have?
🤖 Agent: Found 3 databases
information_schema, myapp, test

💬 You: Show me tables in myapp database
🤖 Agent: Found 2 tables in database 'myapp'
users, orders

💬 You: Describe the users table structure
🤖 Agent: Table structure for myapp.users
| Field | Type | Null | Key | Default | Extra |
|-------|------|------|-----|---------|-------|
| id | int(11) | NO | PRI | NULL | auto_increment |
| name | varchar(100) | NO |  | NULL |  |
| email | varchar(100) | YES | UNI | NULL |  |

💬 You: Select all from users table
🤖 Agent: Query executed on myapp.users
| id | name | email |
|---|---|---|
| 1 | John Doe | john@example.com |
| 2 | Jane Smith | jane@example.com |
```

### 4. Command Line Mode
You can also run single queries from the command line:

```bash
go run main.go "What databases do you have?"
go run main.go "Show tables in myapp"
go run main.go "Count records in users table"
```

## How It Works

1. **MCP Server**: Your existing `main.go` provides the MCP server that connects to MySQL and exposes tools for database operations.

2. **AI Agent**: The agent (`agent/main.go`) starts the MCP server as a subprocess and communicates with it via JSON-RPC over stdin/stdout.

3. **Natural Language Processing**: The agent uses pattern matching to understand user queries and map them to appropriate MCP tool calls:
   - Regex patterns identify query types
   - Entity extraction finds database/table names
   - Query construction builds appropriate SQL

4. **Response Processing**: The agent parses MCP responses and presents them in a user-friendly format.

## Architecture Diagram

```
┌─────────────────┐    JSON-RPC    ┌─────────────────┐    SQL    ┌─────────────┐
│                 │  ◄----------►  │                 │  ◄-----► │             │
│   AI Agent      │                │   MCP Server    │          │   MySQL     │
│                 │                │                 │          │  Database   │
│  - NLP          │                │  - list_dbs     │          │             │
│  - Pattern      │                │  - list_tables  │          │             │
│    Matching     │                │  - describe     │          │             │
│  - User I/O     │                │  - execute_query│          │             │
└─────────────────┘                └─────────────────┘          └─────────────┘
```

## Extending the Agent

To add more intelligent features:

1. **Better NLP**: Integrate with OpenAI API, spaCy, or other NLP libraries
2. **Query Optimization**: Add query planning and optimization
3. **Schema Learning**: Cache and learn database schemas over time
4. **Error Handling**: More intelligent error recovery and suggestions
5. **Security**: Add query validation and access controls
6. **Logging**: Add comprehensive logging and monitoring

## Example Queries

The agent understands various ways of asking the same thing:

**Databases:**
- "What databases do you have?"
- "Show me all databases"
- "List databases"

**Tables:**
- "What tables are in the users database?"
- "Show tables in myapp"
- "List all tables"

**Schema:**
- "Describe the users table"
- "What columns does the orders table have?"
- "Show me the structure of users"

**Data:**
- "Select all from users"
- "Find records in orders table"
- "Get data from users where id = 1"

**Counts:**
- "How many records are in users?"
- "Count rows in orders table"
- "Number of users"

## Troubleshooting

1. **MCP Server not starting**: Check MySQL connection and credentials
2. **Agent can't connect**: Ensure MCP server is running first
3. **No databases found**: Check MySQL permissions
4. **Queries fail**: Verify database and table names exist
