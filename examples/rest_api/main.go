package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"

	"github.com/atlasdb/atlasdb/client"
)

type QueryRequest struct {
	SQL  string `json:"sql"`
	TxID int64  `json:"tx_id,omitempty"`
}

type QueryResponse struct {
	Headers []string   `json:"headers,omitempty"`
	Rows    [][]string `json:"rows,omitempty"`
	Error   string     `json:"error,omitempty"`
}

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/query", handleQuery)

	port := ":3000"
	fmt.Printf("Starting REST API example server on port %s...\n", port)
	log.Fatal(http.ListenAndServe(port, mux))
}

func handleQuery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(QueryResponse{Error: "only POST allowed"})
		return
	}

	var req QueryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(QueryResponse{Error: "invalid json body"})
		return
	}

	// Connect to local AtlasDB cluster node RPC (typically port 9091)
	cli, err := client.NewClient("localhost:9091")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(QueryResponse{Error: fmt.Sprintf("failed to connect to database: %v", err)})
		return
	}
	defer cli.Close()

	rows, err := cli.Execute(req.SQL, req.TxID)
	if err != nil {
		w.WriteHeader(http.StatusOK) // Return query error as message body
		_ = json.NewEncoder(w).Encode(QueryResponse{Error: err.Error()})
		return
	}

	var rowData [][]string
	for rows.Next() {
		rVals := make([]string, len(rows.Headers))
		rPointers := make([]*string, len(rows.Headers))
		for i := range rVals {
			rPointers[i] = &rVals[i]
		}
		_ = rows.Scan(rPointers...)
		rowData = append(rowData, rVals)
	}

	_ = json.NewEncoder(w).Encode(QueryResponse{
		Headers: rows.Headers,
		Rows:    rowData,
	})
}
