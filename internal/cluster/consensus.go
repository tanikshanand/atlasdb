package cluster

import (
	"log/slog"
	"math/rand"
	"sync"
	"time"
)

type ConsensusState string

const (
	StateFollower  ConsensusState = "follower"
	StateCandidate ConsensusState = "candidate"
	StateLeader    ConsensusState = "leader"
)

type ConsensusEngine struct {
	mu           sync.RWMutex
	mm           *MembershipManager
	state        ConsensusState
	currentTerm  int
	votedFor     string
	heartbeat    time.Time
	electionTime time.Duration
	stopChan     chan bool
}

func NewConsensusEngine(mm *MembershipManager) *ConsensusEngine {
	// Set randomized election timeout between 150ms and 300ms
	rand.Seed(time.Now().UnixNano())
	timeout := time.Duration(150+rand.Intn(150)) * time.Millisecond

	return &ConsensusEngine{
		mm:           mm,
		state:        StateFollower,
		currentTerm:  0,
		heartbeat:    time.Now(),
		electionTime: timeout,
		stopChan:     make(chan bool),
	}
}

func (ce *ConsensusEngine) Start() {
	go ce.runLoop()
}

func (ce *ConsensusEngine) Stop() {
	close(ce.stopChan)
}

func (ce *ConsensusEngine) runLoop() {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ce.stopChan:
			return
		case <-ticker.C:
			ce.mu.Lock()
			state := ce.state
			hb := ce.heartbeat
			timeout := ce.electionTime
			ce.mu.Unlock()

			if state == StateLeader {
				// Send heartbeat updates
				ce.sendHeartbeats()
				time.Sleep(50 * time.Millisecond)
			} else {
				if time.Since(hb) > timeout {
					ce.startElection()
				}
			}
		}
	}
}

func (ce *ConsensusEngine) startElection() {
	ce.mu.Lock()
	ce.state = StateCandidate
	ce.currentTerm++
	ce.votedFor = ce.mm.SelfID
	ce.heartbeat = time.Now()
	term := ce.currentTerm
	ce.mu.Unlock()

	slog.Info("Consensus: Starting leader election", "term", term)

	nodes := ce.mm.GetNodes()
	votes := 1 // self vote
	var voteMu sync.Mutex

	var wg sync.WaitGroup
	for _, node := range nodes {
		if node.ID == ce.mm.SelfID {
			continue
		}
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			var reply HeartbeatReply
			err := SendRPC(addr, "Heartbeat", HeartbeatArgs{SenderID: ce.mm.SelfID}, &reply)
			if err == nil && reply.Success {
				voteMu.Lock()
				votes++
				voteMu.Unlock()
			}
		}(node.Address)
	}

	// Wait for RPCs to complete with a deadline
	c := make(chan struct{})
	go func() {
		wg.Wait()
		close(c)
	}()

	select {
	case <-c:
	case <-time.After(100 * time.Millisecond):
	}

	ce.mu.Lock()
	defer ce.mu.Unlock()

	if ce.state == StateCandidate && votes > (len(nodes)/2) {
		ce.state = StateLeader
		ce.mm.SetLeader(ce.mm.SelfID)
		slog.Info("Consensus: Elected as new cluster leader", "term", ce.currentTerm, "votes", votes)
	} else {
		ce.state = StateFollower
		ce.votedFor = ""
	}
}

func (ce *ConsensusEngine) sendHeartbeats() {
	nodes := ce.mm.GetNodes()
	for _, node := range nodes {
		if node.ID == ce.mm.SelfID {
			continue
		}
		go func(n NodeInfo) {
			var reply HeartbeatReply
			err := SendRPC(n.Address, "Heartbeat", HeartbeatArgs{SenderID: ce.mm.SelfID}, &reply)
			if err != nil {
				ce.mm.UpdateStatus(n.ID, false)
			} else {
				ce.mm.UpdateStatus(n.ID, true)
			}
		}(node)
	}
}

func (ce *ConsensusEngine) ResetHeartbeat() {
	ce.mu.Lock()
	defer ce.mu.Unlock()
	ce.heartbeat = time.Now()
}
