package cluster

import (
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
)

type HashRing struct {
	nodes   []uint32
	nodeMap map[uint32]string // Hash value -> Node ID
}

type ShardManager struct {
	ring *HashRing
}

func NewShardManager() *ShardManager {
	return &ShardManager{
		ring: &HashRing{
			nodeMap: make(map[uint32]string),
		},
	}
}

func (s *ShardManager) hash(key string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return h.Sum32()
}

func (s *ShardManager) RebuildRing(nodes []NodeInfo) {
	s.ring.nodes = nil
	s.ring.nodeMap = make(map[uint32]string)

	for _, node := range nodes {
		if !node.Online {
			continue
		}
		// Create virtual nodes for even distribution
		for i := 0; i < 3; i++ {
			vNodeName := fmt.Sprintf("%s-vnode-%d", node.ID, i)
			h := s.hash(vNodeName)
			s.ring.nodes = append(s.ring.nodes, h)
			s.ring.nodeMap[h] = node.ID
		}
	}
	sort.Slice(s.ring.nodes, func(i, j int) bool {
		return s.ring.nodes[i] < s.ring.nodes[j]
	})
}

func (s *ShardManager) GetPrimaryNode(recordKey interface{}) (string, error) {
	if len(s.ring.nodes) == 0 {
		return "", fmt.Errorf("no active nodes available on hash ring")
	}

	var keyStr string
	switch t := recordKey.(type) {
	case string:
		keyStr = t
	case int32:
		keyStr = strconv.Itoa(int(t))
	case int64:
		keyStr = strconv.FormatInt(t, 10)
	default:
		keyStr = fmt.Sprintf("%v", recordKey)
	}

	h := s.hash(keyStr)

	// Binary search on ring points
	idx := sort.Search(len(s.ring.nodes), func(i int) bool {
		return s.ring.nodes[i] >= h
	})

	if idx == len(s.ring.nodes) {
		idx = 0 // Wrap around the ring
	}

	return s.ring.nodeMap[s.ring.nodes[idx]], nil
}
