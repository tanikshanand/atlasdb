package catalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

type DataType string

const (
	TypeInteger   DataType = "INTEGER"
	TypeBigInt    DataType = "BIGINT"
	TypeFloat     DataType = "FLOAT"
	TypeDouble    DataType = "DOUBLE"
	TypeBoolean   DataType = "BOOLEAN"
	TypeText      DataType = "TEXT"
	TypeVarChar   DataType = "VARCHAR"
	TypeDate      DataType = "DATE"
	TypeTimestamp DataType = "TIMESTAMP"
)

type Column struct {
	Name         string   `json:"name"`
	Type         DataType `json:"type"`
	Size         int      `json:"size,omitempty"`
	IsPrimaryKey bool     `json:"is_primary_key"`
	IsNullable   bool     `json:"is_nullable"`
	IsUnique     bool     `json:"is_unique"`
	HasDefault   bool     `json:"has_default"`
	DefaultValue string   `json:"default_value,omitempty"`
}

type TableStats struct {
	RowCount    int64            `json:"row_count"`
	PageCount   int              `json:"page_count"`
	SizeInBytes int64            `json:"size_in_bytes"`
	DistinctEst map[string]int64 `json:"distinct_est"`
}

type TableSchema struct {
	Name    string            `json:"name"`
	Columns []Column          `json:"columns"`
	Stats   TableStats        `json:"stats"`
	Indexes map[string]string `json:"indexes"` // IndexName -> ColumnName
}

type User struct {
	Username     string   `json:"username"`
	PasswordHash string   `json:"password_hash"`
	Roles        []string `json:"roles"`
}

type Role struct {
	Name   string              `json:"name"`
	Grants map[string][]string `json:"grants"` // TableName -> []Privileges (SELECT, INSERT, etc.)
}

type Catalog struct {
	Databases map[string]map[string]TableSchema `json:"databases"`
	Users     map[string]User                   `json:"users"`
	Roles     map[string]Role                   `json:"roles"`
	ActiveDb  string                            `json:"-"`
	dbDir     string                            `json:"-"`
	mu        sync.RWMutex                      `json:"-"`
}

func LoadCatalog(dbDir string) (*Catalog, error) {
	if err := os.MkdirAll(dbDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}

	catPath := filepath.Join(dbDir, "catalog.json")
	cat := &Catalog{
		Databases: make(map[string]map[string]TableSchema),
		Users:     make(map[string]User),
		Roles:     make(map[string]Role),
		dbDir:     dbDir,
	}

	file, err := os.ReadFile(catPath)
	if err == nil {
		if err := json.Unmarshal(file, cat); err != nil {
			return nil, fmt.Errorf("failed to parse catalog metadata: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// Always ensure standard admin user exists by default if empty
	if len(cat.Users) == 0 {
		// SHA256 / plaintext placeholder for 'admin' with pass 'admin' (we will check this in auth.go)
		// For v1.0 we hash it properly or use a simple string comparison. We use a mock hash.
		cat.Users["admin"] = User{
			Username:     "admin",
			PasswordHash: "$2a$10$8k.Q0eOqF1v.oXN15T2WnuzWfQ9J7aB6q7iNfVq2f.j/0UvCeq9Hq", // mock bcrypt for 'admin'
			Roles:        []string{"admin"},
		}
	}

	return cat, nil
}

func (c *Catalog) Save() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	catPath := filepath.Join(c.dbDir, "catalog.json")
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(catPath, data, 0644)
}

func (c *Catalog) CreateDatabase(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.Databases[name]; ok {
		return fmt.Errorf("database already exists: %s", name)
	}

	c.Databases[name] = make(map[string]TableSchema)
	dbPath := filepath.Join(c.dbDir, name)
	if err := os.MkdirAll(dbPath, 0755); err != nil {
		return err
	}

	c.mu.Unlock() // unlock to allow Save() to acquire lock
	defer c.mu.Lock()
	return c.Save()
}

func (c *Catalog) DropDatabase(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.Databases[name]; !ok {
		return fmt.Errorf("database not found: %s", name)
	}

	delete(c.Databases, name)
	if c.ActiveDb == name {
		c.ActiveDb = ""
	}

	dbPath := filepath.Join(c.dbDir, name)
	_ = os.RemoveAll(dbPath)

	c.mu.Unlock()
	defer c.mu.Lock()
	return c.Save()
}

func (c *Catalog) UseDatabase(name string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if _, ok := c.Databases[name]; !ok {
		return fmt.Errorf("database not found: %s", name)
	}
	c.ActiveDb = name
	return nil
}

func (c *Catalog) CreateTable(dbName, tableName string, columns []Column) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	db, ok := c.Databases[dbName]
	if !ok {
		return fmt.Errorf("database not found: %s", dbName)
	}

	if _, ok := db[tableName]; ok {
		return fmt.Errorf("table already exists: %s", tableName)
	}

	// Validate columns
	hasPrimary := false
	colNames := make(map[string]bool)
	for _, col := range columns {
		if col.Name == "" {
			return fmt.Errorf("column name cannot be empty")
		}
		if colNames[col.Name] {
			return fmt.Errorf("duplicate column name: %s", col.Name)
		}
		colNames[col.Name] = true
		if col.IsPrimaryKey {
			hasPrimary = true
		}
	}

	if !hasPrimary {
		return fmt.Errorf("table %s must define a primary key", tableName)
	}

	schema := TableSchema{
		Name:    tableName,
		Columns: columns,
		Stats: TableStats{
			RowCount:    0,
			PageCount:   0,
			SizeInBytes: 0,
			DistinctEst: make(map[string]int64),
		},
		Indexes: make(map[string]string),
	}

	db[tableName] = schema

	c.mu.Unlock()
	defer c.mu.Lock()
	return c.Save()
}

func (c *Catalog) DropTable(dbName, tableName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	db, ok := c.Databases[dbName]
	if !ok {
		return fmt.Errorf("database not found: %s", dbName)
	}

	if _, ok := db[tableName]; !ok {
		return fmt.Errorf("table not found: %s", tableName)
	}

	delete(db, tableName)

	c.mu.Unlock()
	defer c.mu.Lock()
	return c.Save()
}

func (c *Catalog) GetSchema(dbName, tableName string) (*TableSchema, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	db, ok := c.Databases[dbName]
	if !ok {
		return nil, fmt.Errorf("database not found: %s", dbName)
	}

	schema, ok := db[tableName]
	if !ok {
		return nil, fmt.Errorf("table not found: %s", tableName)
	}

	return &schema, nil
}

func (c *Catalog) AddIndex(dbName, tableName, indexName, colName string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	db, ok := c.Databases[dbName]
	if !ok {
		return fmt.Errorf("database not found: %s", dbName)
	}

	schema, ok := db[tableName]
	if !ok {
		return fmt.Errorf("table not found: %s", tableName)
	}

	if _, ok := schema.Indexes[indexName]; ok {
		return fmt.Errorf("index already exists: %s", indexName)
	}

	// Verify column exists
	colExists := false
	for _, col := range schema.Columns {
		if col.Name == colName {
			colExists = true
			break
		}
	}
	if !colExists {
		return fmt.Errorf("column not found: %s in table %s", colName, tableName)
	}

	schema.Indexes[indexName] = colName
	db[tableName] = schema

	c.mu.Unlock()
	defer c.mu.Lock()
	return c.Save()
}
