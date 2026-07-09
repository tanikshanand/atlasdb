package cluster

import (
	"sync"
)

type NodeInfo struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Role    string `json:"role"` // "leader", "follower"
	Online  bool   `json:"online"`
}

type MembershipManager struct {
	SelfID string
	nodes  map[string]*NodeInfo
	mu     sync.RWMutex
}

func NewMembershipManager(selfID string, selfAddr string) *MembershipManager {
	mm := &MembershipManager{
		SelfID: selfID,
		nodes:  make(map[string]*NodeInfo),
	}
	mm.nodes[selfID] = &NodeInfo{
		ID:      selfID,
		Address: selfAddr,
		Role:    "follower",
		Online:  true,
	}
	return mm
}

func (mm *MembershipManager) AddNode(info NodeInfo) {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	mm.nodes[info.ID] = &NodeInfo{
		ID:      info.ID,
		Address: info.Address,
		Role:    info.Role,
		Online:  info.Online,
	}
}

func (mm *MembershipManager) RemoveNode(id string) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	delete(mm.nodes, id)
}

func (mm *MembershipManager) UpdateStatus(id string, online bool) {
	mm.mu.Lock()
	defer mm.mu.Unlock()
	if n, ok := mm.nodes[id]; ok {
		n.Online = online
	}
}

func (mm *MembershipManager) SetLeader(id string) {
	mm.mu.Lock()
	defer mm.mu.Unlock()

	for k, n := range mm.nodes {
		if k == id {
			n.Role = "leader"
		} else {
			n.Role = "follower"
		}
	}
}

func (mm *MembershipManager) GetNodes() []NodeInfo {
	mm.mu.RLock()
	defer mm.mu.RUnlock()

	var list []NodeInfo
	for _, n := range mm.nodes {
		list = append(list, *n)
	}
	return list
}

func (mm *MembershipManager) GetLeader() (NodeInfo, bool) {
	mm.mu.RLock()
	defer mm.mu.RUnlock()

	for _, n := range mm.nodes {
		if n.Role == "leader" && n.Online {
			return *n, true
		}
	}
	return NodeInfo{}, false
}
