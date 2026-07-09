package index

import (
	"encoding/binary"
	"fmt"
	"sync"

	"github.com/atlasdb/atlasdb/internal/storage/buffer"
	"github.com/atlasdb/atlasdb/internal/storage/page"
	"github.com/atlasdb/atlasdb/internal/storage/record"
)

const (
	MaxKeys = 40 // Keep it small to force split scenarios in tests
)

type BPlusTree struct {
	bpm        *buffer.BufferPoolManager
	filename   string
	rootPageID int32
	mu         sync.RWMutex
}

func NewBPlusTree(bpm *buffer.BufferPoolManager, filename string) (*BPlusTree, error) {
	// Check if file is empty
	pages, err := bpm.FetchPage(filename, 0)
	if err != nil && pages == nil {
		// Initialize root page
		root, err := bpm.NewPage(filename)
		if err != nil {
			return nil, err
		}
		root.SetType(page.TypeBTreeLeaf)
		binary.BigEndian.PutUint32(root.Data[1:], 0xFFFFFFFF) // Parent ID = -1
		binary.BigEndian.PutUint32(root.Data[5:], 0xFFFFFFFF) // Next ID = -1
		binary.BigEndian.PutUint32(root.Data[9:], 0xFFFFFFFF) // Prev ID = -1
		binary.BigEndian.PutUint16(root.Data[13:], 0)         // Key Count = 0

		_ = bpm.UnpinPage(filename, root.ID, true)
		return &BPlusTree{
			bpm:        bpm,
			filename:   filename,
			rootPageID: root.ID,
		}, nil
	}

	if pages != nil {
		_ = bpm.UnpinPage(filename, 0, false)
	}

	return &BPlusTree{
		bpm:        bpm,
		filename:   filename,
		rootPageID: 0,
	}, nil
}

// B+ Tree Page Layout:
// Byte 0: PageType (0x02 = Leaf, 0x03 = Internal)
// Byte 1-4: ParentPageID (int32)
// Byte 5-8: NextPageID/Child0 (int32)
// Byte 9-12: PrevPageID (int32) (leaves only)
// Byte 13-14: KeyCount (uint16)
// Byte 15+: Keys (int64) and Values (RID for leaf, PageID for internal)

func (t *BPlusTree) getParentID(p *page.Page) int32 {
	return int32(binary.BigEndian.Uint32(p.Data[1:]))
}

func (t *BPlusTree) setParentID(p *page.Page, pid int32) {
	binary.BigEndian.PutUint32(p.Data[1:], uint32(pid))
}

func (t *BPlusTree) getNextID(p *page.Page) int32 {
	return int32(binary.BigEndian.Uint32(p.Data[5:]))
}

func (t *BPlusTree) setNextID(p *page.Page, nid int32) {
	binary.BigEndian.PutUint32(p.Data[5:], uint32(nid))
}

func (t *BPlusTree) getPrevID(p *page.Page) int32 {
	return int32(binary.BigEndian.Uint32(p.Data[9:]))
}

func (t *BPlusTree) setPrevID(p *page.Page, pid int32) {
	binary.BigEndian.PutUint32(p.Data[9:], uint32(pid))
}

func (t *BPlusTree) getKeyCount(p *page.Page) uint16 {
	return binary.BigEndian.Uint16(p.Data[13:])
}

func (t *BPlusTree) setKeyCount(p *page.Page, count uint16) {
	binary.BigEndian.PutUint16(p.Data[13:], count)
}

// Serialization helpers
func (t *BPlusTree) getLeafEntry(p *page.Page, idx int) (int64, record.RID) {
	offset := 15 + idx*(8+8)
	key := int64(binary.BigEndian.Uint64(p.Data[offset:]))
	pid := int32(binary.BigEndian.Uint32(p.Data[offset+8:]))
	sid := int32(binary.BigEndian.Uint32(p.Data[offset+12:]))
	return key, record.RID{PageID: pid, SlotID: sid}
}

func (t *BPlusTree) setLeafEntry(p *page.Page, idx int, key int64, rid record.RID) {
	offset := 15 + idx*(8+8)
	binary.BigEndian.PutUint64(p.Data[offset:], uint64(key))
	binary.BigEndian.PutUint32(p.Data[offset+8:], uint32(rid.PageID))
	binary.BigEndian.PutUint32(p.Data[offset+12:], uint32(rid.SlotID))
}

func (t *BPlusTree) getInternalEntry(p *page.Page, idx int) (int64, int32) {
	offset := 15 + idx*(8+4)
	key := int64(binary.BigEndian.Uint64(p.Data[offset:]))
	childID := int32(binary.BigEndian.Uint32(p.Data[offset+8:]))
	return key, childID
}

func (t *BPlusTree) setInternalEntry(p *page.Page, idx int, key int64, childID int32) {
	offset := 15 + idx*(8+4)
	binary.BigEndian.PutUint64(p.Data[offset:], uint64(key))
	binary.BigEndian.PutUint32(p.Data[offset+8:], uint32(childID))
}

func (t *BPlusTree) Search(key int64) ([]record.RID, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	leaf, err := t.findLeafPage(key)
	if err != nil {
		return nil, err
	}
	defer t.bpm.UnpinPage(t.filename, leaf.ID, false)

	count := t.getKeyCount(leaf)
	var rids []record.RID
	for i := 0; i < int(count); i++ {
		k, rid := t.getLeafEntry(leaf, i)
		if k == key {
			rids = append(rids, rid)
		}
	}
	return rids, nil
}

func (t *BPlusTree) SearchRange(start int64, end int64) ([]record.RID, error) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	leaf, err := t.findLeafPage(start)
	if err != nil {
		return nil, err
	}

	var rids []record.RID
	curr := leaf

	for {
		count := t.getKeyCount(curr)
		for i := 0; i < int(count); i++ {
			k, rid := t.getLeafEntry(curr, i)
			if k >= start && k <= end {
				rids = append(rids, rid)
			}
		}

		nextID := t.getNextID(curr)
		t.bpm.UnpinPage(t.filename, curr.ID, false)

		if nextID == -1 {
			break
		}

		curr, err = t.bpm.FetchPage(t.filename, nextID)
		if err != nil {
			return nil, err
		}
	}

	return rids, nil
}

func (t *BPlusTree) Insert(key int64, rid record.RID) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	leaf, err := t.findLeafPage(key)
	if err != nil {
		return err
	}

	count := t.getKeyCount(leaf)
	// Find insert position
	insertIdx := 0
	for insertIdx < int(count) {
		k, _ := t.getLeafEntry(leaf, insertIdx)
		if k > key {
			break
		}
		insertIdx++
	}

	// Shift elements
	for i := int(count); i > insertIdx; i-- {
		k, r := t.getLeafEntry(leaf, i-1)
		t.setLeafEntry(leaf, i, k, r)
	}

	t.setLeafEntry(leaf, insertIdx, key, rid)
	t.setKeyCount(leaf, count+1)

	if t.getKeyCount(leaf) > MaxKeys {
		err = t.splitLeaf(leaf)
		if err != nil {
			_ = t.bpm.UnpinPage(t.filename, leaf.ID, true)
			return err
		}
	}

	return t.bpm.UnpinPage(t.filename, leaf.ID, true)
}

func (t *BPlusTree) findLeafPage(key int64) (*page.Page, error) {
	currID := t.rootPageID
	for {
		p, err := t.bpm.FetchPage(t.filename, currID)
		if err != nil {
			return nil, err
		}

		if p.GetType() == page.TypeBTreeLeaf {
			return p, nil
		}

		// Traverse Internal Node
		count := t.getKeyCount(p)
		childID := t.getNextID(p) // Child0 is stored in NextPageID slot in header

		for i := 0; i < int(count); i++ {
			k, child := t.getInternalEntry(p, i)
			if key >= k {
				childID = child
			} else {
				break
			}
		}

		_ = t.bpm.UnpinPage(t.filename, p.ID, false)
		currID = childID
	}
}

func (t *BPlusTree) splitLeaf(leaf *page.Page) error {
	newLeaf, err := t.bpm.NewPage(t.filename)
	if err != nil {
		return err
	}
	newLeaf.SetType(page.TypeBTreeLeaf)

	count := t.getKeyCount(leaf)
	splitIdx := count / 2

	// Move keys to new leaf
	newCount := uint16(0)
	for i := splitIdx; i < count; i++ {
		k, r := t.getLeafEntry(leaf, int(i))
		t.setLeafEntry(newLeaf, int(newCount), k, r)
		newCount++
	}

	t.setKeyCount(leaf, splitIdx)
	t.setKeyCount(newLeaf, newCount)

	// Update linkages
	nextID := t.getNextID(leaf)
	t.setNextID(newLeaf, nextID)
	t.setPrevID(newLeaf, leaf.ID)
	t.setNextID(leaf, newLeaf.ID)
	if nextID != -1 {
		nextPage, err := t.bpm.FetchPage(t.filename, nextID)
		if err == nil {
			t.setPrevID(nextPage, newLeaf.ID)
			_ = t.bpm.UnpinPage(t.filename, nextID, true)
		}
	}

	parentID := t.getParentID(leaf)
	t.setParentID(newLeaf, parentID)

	// Get first key of new leaf as splitting key
	splitKey, _ := t.getLeafEntry(newLeaf, 0)

	_ = t.bpm.UnpinPage(t.filename, newLeaf.ID, true)

	return t.insertIntoParent(leaf.ID, splitKey, newLeaf.ID, parentID)
}

func (t *BPlusTree) insertIntoParent(leftID int32, key int64, rightID int32, parentID int32) error {
	if parentID == -1 {
		// Split root! Create new root page
		newRoot, err := t.bpm.NewPage(t.filename)
		if err != nil {
			return err
		}
		newRoot.SetType(page.TypeBTreeInternal)
		t.setParentID(newRoot, -1)
		t.setNextID(newRoot, leftID) // Child 0
		t.setKeyCount(newRoot, 1)
		t.setInternalEntry(newRoot, 0, key, rightID)

		t.rootPageID = newRoot.ID

		// Update children's parent pointers
		left, err := t.bpm.FetchPage(t.filename, leftID)
		if err == nil {
			t.setParentID(left, newRoot.ID)
			_ = t.bpm.UnpinPage(t.filename, leftID, true)
		}
		right, err := t.bpm.FetchPage(t.filename, rightID)
		if err == nil {
			t.setParentID(right, newRoot.ID)
			_ = t.bpm.UnpinPage(t.filename, rightID, true)
		}

		_ = t.bpm.UnpinPage(t.filename, newRoot.ID, true)
		return nil
	}

	parent, err := t.bpm.FetchPage(t.filename, parentID)
	if err != nil {
		return err
	}

	count := t.getKeyCount(parent)
	insertIdx := 0
	for insertIdx < int(count) {
		k, _ := t.getInternalEntry(parent, insertIdx)
		if k > key {
			break
		}
		insertIdx++
	}

	// Shift internal entries
	for i := int(count); i > insertIdx; i-- {
		k, child := t.getInternalEntry(parent, i-1)
		t.setInternalEntry(parent, i, k, child)
	}

	t.setInternalEntry(parent, insertIdx, key, rightID)
	t.setKeyCount(parent, count+1)

	// Update parent pointer of right child
	right, err := t.bpm.FetchPage(t.filename, rightID)
	if err == nil {
		t.setParentID(right, parent.ID)
		_ = t.bpm.UnpinPage(t.filename, rightID, true)
	}

	if t.getKeyCount(parent) > MaxKeys {
		err = t.splitInternal(parent)
		if err != nil {
			_ = t.bpm.UnpinPage(t.filename, parent.ID, true)
			return err
		}
	}

	return t.bpm.UnpinPage(t.filename, parent.ID, true)
}

func (t *BPlusTree) splitInternal(parent *page.Page) error {
	newParent, err := t.bpm.NewPage(t.filename)
	if err != nil {
		return err
	}
	newParent.SetType(page.TypeBTreeInternal)

	count := t.getKeyCount(parent)
	splitIdx := count / 2

	// Splitting key goes up to grandparent
	splitKey, rightChild0 := t.getInternalEntry(parent, int(splitIdx))

	// Move keys to new parent
	t.setNextID(newParent, rightChild0) // Child0 of new parent
	newCount := uint16(0)
	for i := splitIdx + 1; i < count; i++ {
		k, child := t.getInternalEntry(parent, int(i))
		t.setInternalEntry(newParent, int(newCount), k, child)
		newCount++
	}

	t.setKeyCount(parent, splitIdx)
	t.setKeyCount(newParent, newCount)

	grandparentID := t.getParentID(parent)
	t.setParentID(newParent, grandparentID)

	// Update child pointers to point to newParent
	child0, err := t.bpm.FetchPage(t.filename, rightChild0)
	if err == nil {
		t.setParentID(child0, newParent.ID)
		_ = t.bpm.UnpinPage(t.filename, rightChild0, true)
	}
	for i := 0; i < int(newCount); i++ {
		_, childID := t.getInternalEntry(newParent, i)
		child, err := t.bpm.FetchPage(t.filename, childID)
		if err == nil {
			t.setParentID(child, newParent.ID)
			_ = t.bpm.UnpinPage(t.filename, childID, true)
		}
	}

	_ = t.bpm.UnpinPage(t.filename, newParent.ID, true)

	return t.insertIntoParent(parent.ID, splitKey, newParent.ID, grandparentID)
}

// IndexManager tracks all table indexes and synchronizes updates
type IndexManager struct {
	bpm   *buffer.BufferPoolManager
	mu    sync.RWMutex
	trees map[string]*BPlusTree // key: "dbName:tableName:colName", val: IndexTree
	dbDir string
}

func NewIndexManager(bpm *buffer.BufferPoolManager, dbDir string) *IndexManager {
	return &IndexManager{
		bpm:   bpm,
		trees: make(map[string]*BPlusTree),
		dbDir: dbDir,
	}
}

func (im *IndexManager) makeKey(dbName, tableName, colName string) string {
	return fmt.Sprintf("%s:%s:%s", dbName, tableName, colName)
}

func (im *IndexManager) GetIndex(dbName, tableName, colName string) (*BPlusTree, error) {
	im.mu.Lock()
	defer im.mu.Unlock()

	key := im.makeKey(dbName, tableName, colName)
	if tree, ok := im.trees[key]; ok {
		return tree, nil
	}

	idxFilename := filepath.Join(im.dbDir, dbName, fmt.Sprintf("%s.%s.idx", tableName, colName))
	tree, err := NewBPlusTree(im.bpm, idxFilename)
	if err != nil {
		return nil, err
	}

	im.trees[key] = tree
	return tree, nil
}

func (im *IndexManager) DropIndex(dbName, tableName, colName string) error {
	im.mu.Lock()
	defer im.mu.Unlock()

	key := im.makeKey(dbName, tableName, colName)
	delete(im.trees, key)

	idxFilename := filepath.Join(im.dbDir, dbName, fmt.Sprintf("%s.%s.idx", tableName, colName))
	_ = im.bpm.FlushPage(idxFilename, 0)
	_ = im.bpm.dm.CloseFile(idxFilename)
	return os.Remove(idxFilename)
}
