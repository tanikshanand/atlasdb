package client

import (
	"fmt"
	"net"
	"net/rpc"
	"time"

	"github.com/atlasdb/atlasdb/internal/cluster"
)

type Client struct {
	addr   string
	client *rpc.Client
}

type Row struct {
	Values []string
}

type Rows struct {
	Headers []string
	rows    [][]string
	curr    int
}

func (r *Rows) Next() bool {
	if r.curr >= len(r.rows) {
		return false
	}
	r.curr++
	return true
}

func (r *Rows) Scan(dest ...*string) error {
	if r.curr == 0 || r.curr > len(r.rows) {
		return fmt.Errorf("scan called on invalid rows cursor")
	}

	row := r.rows[r.curr-1]
	for i, val := range row {
		if i < len(dest) {
			*dest[i] = val
		}
	}
	return nil
}

func NewClient(addr string) (*Client, error) {
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to AtlasDB node at %s: %w", addr, err)
	}

	return &Client{
		addr:   addr,
		client: rpc.NewClient(conn),
	}, nil
}

func (c *Client) Close() error {
	if c.client != nil {
		return c.client.Close()
	}
	return nil
}

func (c *Client) Execute(query string, txID int64) (*Rows, error) {
	var reply cluster.ExecuteReply
	args := cluster.ExecuteArgs{
		Query: query,
		TxID:  txID,
	}

	err := c.client.Call("ClusterService.ExecuteRemote", args, &reply)
	if err != nil {
		return nil, err
	}

	if reply.Err != "" {
		return nil, fmt.Errorf("execution error: %s", reply.Err)
	}

	return &Rows{
		Headers: reply.Headers,
		rows:    reply.Rows,
		curr:    0,
	}, nil
}
