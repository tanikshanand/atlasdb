package cluster

import (
	"fmt"
	"net"
	"net/rpc"
	"sync"
	"time"

	"github.com/atlasdb/atlasdb/internal/storage/record"
)

type HeartbeatArgs struct {
	SenderID string
}

type HeartbeatReply struct {
	ReceiverID string
	Success    bool
}

type JoinArgs struct {
	NodeID  string
	Address string
}

type JoinReply struct {
	LeaderID string
	Nodes    []NodeInfo
	Success  bool
}

type PrecommitArgs struct {
	TxID      int64
	TableName string
	Records   [][]record.Value
}

type PrecommitReply struct {
	VoteCommit bool
	Reason     string
}

type CommitArgs struct {
	TxID int64
}

type CommitReply struct {
	Success bool
}

type AbortArgs struct {
	TxID int64
}

type AbortReply struct {
	Success bool
}

type ExecuteArgs struct {
	Query string
	TxID  int64
}

type ExecuteReply struct {
	Headers []string
	Rows    [][]string
	Err     string
}

type RPCServer struct {
	addr     string
	listener net.Listener
	mu       sync.Mutex
	closed   bool
}

type RPCService struct {
	mm     *MembershipManager
	quorum func(cmd string) error
	exec   func(query string, txID int64) (ExecuteReply, error)
	txPrep func(txID int64, table string, records [][]record.Value) bool
	txCom  func(txID int64) bool
	txAbr  func(txID int64) bool
}

func NewRPCServer(addr string) *RPCServer {
	return &RPCServer{
		addr: addr,
	}
}

func (s *RPCServer) Start(service *RPCService) error {
	err := rpc.RegisterName("ClusterService", service)
	if err != nil {
		return err
	}

	l, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	s.listener = l

	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				s.mu.Lock()
				closed := s.closed
				s.mu.Unlock()
				if closed {
					return
				}
				continue
			}
			go rpc.ServeConn(conn)
		}
	}()
	return nil
}

func (s *RPCServer) Stop() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	if s.listener != nil {
		_ = s.listener.Close()
	}
}

// Client helper
func SendRPC(addr string, method string, args interface{}, reply interface{}) error {
	conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
	if err != nil {
		return err
	}
	defer conn.Close()

	client := rpc.NewClient(conn)
	defer client.Close()

	return client.Call("ClusterService."+method, args, reply)
}

// RPC Service endpoint implementations
func (s *RPCService) Heartbeat(args HeartbeatArgs, reply *HeartbeatReply) error {
	reply.ReceiverID = s.mm.SelfID
	reply.Success = true
	s.mm.UpdateStatus(args.SenderID, true)
	return nil
}

func (s *RPCService) Join(args JoinArgs, reply *JoinReply) error {
	s.mm.AddNode(NodeInfo{
		ID:      args.NodeID,
		Address: args.Address,
		Role:    "follower",
		Online:  true,
	})

	leader, _ := s.mm.GetLeader()
	reply.LeaderID = leader.ID
	reply.Nodes = s.mm.GetNodes()
	reply.Success = true
	return nil
}

func (s *RPCService) Precommit(args PrecommitArgs, reply *PrecommitReply) error {
	if s.txPrep != nil && s.txPrep(args.TxID, args.TableName, args.Records) {
		reply.VoteCommit = true
	} else {
		reply.VoteCommit = false
		reply.Reason = "local constraint verification or write lock timeout failed"
	}
	return nil
}

func (s *RPCService) Commit(args CommitArgs, reply *CommitReply) error {
	if s.txCom != nil && s.txCom(args.TxID) {
		reply.Success = true
	} else {
		reply.Success = false
	}
	return nil
}

func (s *RPCService) Abort(args AbortArgs, reply *AbortReply) error {
	if s.txAbr != nil && s.txAbr(args.TxID) {
		reply.Success = true
	} else {
		reply.Success = false
	}
	return nil
}

func (s *RPCService) ExecuteRemote(args ExecuteArgs, reply *ExecuteReply) error {
	if s.exec != nil {
		rep, err := s.exec(args.Query, args.TxID)
		if err != nil {
			reply.Err = err.Error()
			return nil
		}
		*reply = rep
	} else {
		reply.Err = "query executor service not registered"
	}
	return nil
}
