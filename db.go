package main

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unsafe"
)

var byteOrder = chooseByteOrder()

const PROMPT = "db > "

type ExecuteResult int

const (
	EXECUTE_SUCCESS ExecuteResult = iota
	EXECUTE_DUPLICATE_KEY
	EXECUTE_TABLE_FULL
)

type MetaCommandResult int

const (
	META_COMMAND_SUCCESS MetaCommandResult = iota
	META_COMMAND_UNRECOGNIZED_COMMAND
)

type PrepareResult int

const (
	PREPARE_SUCCESS PrepareResult = iota
	PREPARE_NEGATIVE_ID
	PREPARE_STRING_TOO_LONG
	PREPARE_SYNTAX_ERROR
	PREPARE_UNRECOGNIZED_STATEMENT
)

type StatementType int

const (
	STATEMENT_INSERT StatementType = iota
	STATEMENT_SELECT
)

const (
	COLUMN_USERNAME_SIZE = 32
	COLUMN_EMAIL_SIZE    = 255
)

const (
	ID_SIZE         = unsafe.Sizeof(Row{}.id)
	USERNAME_SIZE   = unsafe.Sizeof(Row{}.username)
	EMAIL_SIZE      = unsafe.Sizeof(Row{}.email)
	ID_OFFSET       = unsafe.Offsetof(Row{}.id)
	USERNAME_OFFSET = unsafe.Offsetof(Row{}.username)
	EMAIL_OFFSET    = unsafe.Offsetof(Row{}.email)
	ROW_SIZE        = ID_SIZE + USERNAME_SIZE + EMAIL_SIZE
)

const (
	PAGE_SIZE       = 4096
	TABLE_MAX_PAGES = 100
)

type NodeType int

const (
	NODE_INTERNAL NodeType = iota
	NODE_LEAF
)

/* Common Node Header Layout */
const (
	NODE_TYPE_SIZE          = unsafe.Sizeof(uint8(0))
	NODE_TYPE_OFFSET        = 0
	IS_ROOT_SIZE            = unsafe.Sizeof(uint8(0))
	IS_ROOT_OFFSET          = NODE_TYPE_SIZE
	PARENT_POINTER_SIZE     = unsafe.Sizeof(uint32(0))
	PARENT_POINTER_OFFSET   = IS_ROOT_OFFSET + IS_ROOT_SIZE
	COMMON_NODE_HEADER_SIZE = NODE_TYPE_SIZE + IS_ROOT_SIZE + PARENT_POINTER_SIZE
)

/*
 * Internal Node Header Layout
 */
const (
	INTERNAL_NODE_NUM_KEYS_SIZE      = unsafe.Sizeof(uint32(0))
	INTERNAL_NODE_NUM_KEYS_OFFSET    = COMMON_NODE_HEADER_SIZE
	INTERNAL_NODE_RIGHT_CHILD_SIZE   = unsafe.Sizeof(uint32(0))
	INTERNAL_NODE_RIGHT_CHILD_OFFSET = INTERNAL_NODE_NUM_KEYS_OFFSET + INTERNAL_NODE_NUM_KEYS_SIZE
	INTERNAL_NODE_HEADER_SIZE        = COMMON_NODE_HEADER_SIZE + INTERNAL_NODE_NUM_KEYS_SIZE + INTERNAL_NODE_RIGHT_CHILD_SIZE
)

/*
 * Internal Node Body Layout
 */
const (
	INTERNAL_NODE_KEY_SIZE   = unsafe.Sizeof(uint32(0))
	INTERNAL_NODE_CHILD_SIZE = unsafe.Sizeof(uint32(0))
	INTERNAL_NODE_CELL_SIZE  = INTERNAL_NODE_CHILD_SIZE + INTERNAL_NODE_KEY_SIZE
	/* Keep this small for testing */
	INTERNAL_NODE_MAX_CELLS = 3
)

/* Leaf Node Header Layout */
const (
	LEAF_NODE_NUM_CELLS_SIZE   = unsafe.Sizeof(uint32(0))
	LEAF_NODE_NUM_CELLS_OFFSET = COMMON_NODE_HEADER_SIZE
	LEAF_NODE_NEXT_LEAF_SIZE   = unsafe.Sizeof(uint32(0))
	LEAF_NODE_NEXT_LEAF_OFFSET = LEAF_NODE_NUM_CELLS_OFFSET + LEAF_NODE_NUM_CELLS_SIZE
	LEAF_NODE_HEADER_SIZE      = COMMON_NODE_HEADER_SIZE + LEAF_NODE_NUM_CELLS_SIZE + LEAF_NODE_NEXT_LEAF_SIZE
)

/* Leaf Node Body Layout */
const (
	LEAF_NODE_KEY_SIZE          = unsafe.Sizeof(uint32(0))
	LEAF_NODE_KEY_OFFSET        = 0
	LEAF_NODE_VALUE_SIZE        = ROW_SIZE
	LEAF_NODE_VALUE_OFFSET      = LEAF_NODE_KEY_OFFSET + LEAF_NODE_KEY_SIZE
	LEAF_NODE_CELL_SIZE         = LEAF_NODE_KEY_SIZE + LEAF_NODE_VALUE_SIZE
	LEAF_NODE_SPACE_FOR_CELLS   = PAGE_SIZE - LEAF_NODE_HEADER_SIZE
	LEAF_NODE_MAX_CELLS         = LEAF_NODE_SPACE_FOR_CELLS / LEAF_NODE_CELL_SIZE
	LEAF_NODE_RIGHT_SPLIT_COUNT = (LEAF_NODE_MAX_CELLS + 1) / 2
	LEAF_NODE_LEFT_SPLIT_COUNT  = (LEAF_NODE_MAX_CELLS + 1) - LEAF_NODE_RIGHT_SPLIT_COUNT
)

type Row struct {
	id       uint32
	username [COLUMN_USERNAME_SIZE]byte
	email    [COLUMN_EMAIL_SIZE]byte
}

func (row *Row) serialize(destination unsafe.Pointer) {
	copy(((*[ROW_SIZE]byte)(destination))[:],
		((*[ROW_SIZE]byte)(unsafe.Pointer(row)))[:])
}

func (row *Row) deserialize(source unsafe.Pointer) {
	copy(((*[ROW_SIZE]byte)(unsafe.Pointer(row)))[:],
		((*[ROW_SIZE]byte)(source))[:])
}

func (row Row) String() string {
	username := strings.TrimRightFunc(string(row.username[:]), func(r rune) bool { return r == '\x00' })
	email := strings.TrimRightFunc(string(row.email[:]), func(r rune) bool { return r == '\x00' })
	return fmt.Sprintf("(%d, %s, %s)", row.id, username, email)
}

type Statement struct {
	typ StatementType
	row Row // only used by insert statement
}

func (statement *Statement) prepare(input string) PrepareResult {
	if strings.HasPrefix(input, "insert") {
		return statement.prepareInsert(input)
	}

	if strings.HasPrefix(input, "select") {
		statement.typ = STATEMENT_SELECT
		return PREPARE_SUCCESS
	}

	return PREPARE_UNRECOGNIZED_STATEMENT
}

func (statement *Statement) prepareInsert(input string) PrepareResult {
	statement.typ = STATEMENT_INSERT

	fields := strings.Fields(input)
	if len(fields) != 4 {
		return PREPARE_SYNTAX_ERROR
	}
	ids, username, email := fields[1], fields[2], fields[3]

	if ids == "" || username == "" || email == "" {
		return PREPARE_SYNTAX_ERROR
	}

	id, err := strconv.Atoi(ids)
	if err != nil {
		return PREPARE_SYNTAX_ERROR
	}

	if id < 0 {
		return PREPARE_NEGATIVE_ID
	}

	if len(username) > COLUMN_USERNAME_SIZE {
		return PREPARE_STRING_TOO_LONG
	}

	if len(email) > COLUMN_EMAIL_SIZE {
		return PREPARE_STRING_TOO_LONG
	}

	statement.row.id = uint32(id)
	copy(statement.row.username[:], []byte(username))
	copy(statement.row.email[:], []byte(email))

	return PREPARE_SUCCESS
}

type Pager struct {
	file       *os.File
	fileLength int64
	numPages   uint32
	pages      [TABLE_MAX_PAGES]unsafe.Pointer
}

func pagerOpen(filename string) *Pager {
	file, err := os.OpenFile(filename, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		fmt.Println("Unable to open file")
		os.Exit(1)
	}
	fileInfo, err := file.Stat()
	if err != nil {
		fmt.Println("Unable to get file info")
		os.Exit(1)
	}

	pager := new(Pager)
	pager.file = file
	pager.fileLength = fileInfo.Size()
	pager.numPages = uint32(pager.fileLength / PAGE_SIZE)

	if fileInfo.Size()%PAGE_SIZE != 0 {
		fmt.Println("Db file is not a whole number of pages. Corrupt file.")
		os.Exit(1)
	}

	return pager
}

func (pager *Pager) getPage(pageNum uint32) unsafe.Pointer {
	if pageNum > TABLE_MAX_PAGES {
		fmt.Printf("Tried to fetch page number out of bounds. %d > %d\n", pageNum, TABLE_MAX_PAGES)
		os.Exit(1)
	}

	if pager.pages[pageNum] == nil {
		// Cache miss. Allocate memory and load from file.
		bytes := make([]byte, PAGE_SIZE)
		page := unsafe.Pointer(&bytes[0])
		numPages := pager.fileLength / PAGE_SIZE

		// We might save a partial page at the end of the file
		if pager.fileLength%PAGE_SIZE != 0 {
			numPages += 1
		}

		if pageNum < uint32(numPages) {
			pager.file.Seek(int64(pageNum*PAGE_SIZE), io.SeekStart)
			t := make([]byte, PAGE_SIZE)
			_, err := pager.file.Read(t)
			if err != nil {
				fmt.Printf("Error reading file: %s\n", err)
				os.Exit(1)
			}
			copy(((*[PAGE_SIZE]byte)(page))[:], t)
		}

		pager.pages[pageNum] = page

		if pageNum >= pager.numPages {
			pager.numPages = pageNum + 1
		}
	}

	return pager.pages[pageNum]
}

func (pager *Pager) getUnusedPageNum() uint32 {
	return pager.numPages
}

func (pager *Pager) flush(pageNum int) {
	if pager.pages[pageNum] == nil {
		fmt.Println("Tried to flush null page.")
		os.Exit(1)
	}

	_, err := pager.file.Seek(int64(pageNum*PAGE_SIZE), io.SeekStart)
	if err != nil {
		fmt.Printf("Error seeking: %s\n", err)
		os.Exit(1)
	}

	t := (*[PAGE_SIZE]byte)(pager.pages[pageNum])[:PAGE_SIZE]
	_, err = pager.file.Write(t)

	if err != nil {
		fmt.Printf("Error writing: %s\n", err)
		os.Exit(1)
	}
}

func (pager *Pager) printTree(pageNum uint32, indentationLevel int) {
	indent := func(level int) {
		for range level {
			fmt.Print("  ")
		}
	}
	node := LeafNode{pager.getPage(pageNum)}
	switch node.getNodeType() {
	case NODE_LEAF:
		numKeys := node.getNumCells()
		indent(indentationLevel)
		fmt.Printf("- leaf (size %d)\n", numKeys)
		for i := range numKeys {
			indent(indentationLevel + 1)
			fmt.Printf("- %d\n", node.getKey(i))
		}
	case NODE_INTERNAL:
		numKeys := node.getInternalNodeNumKeys()
		indent(indentationLevel)
		fmt.Printf("- internal (size %d)\n", numKeys)
		for i := range numKeys {
			child := node.getInternalNodeChild(i)
			pager.printTree(child, indentationLevel+1)
			indent(indentationLevel + 1)
			fmt.Printf("- key %d\n", node.getInternalNodeKey(i))
		}
		child := node.getInternalNodeRightChild()
		pager.printTree(child, indentationLevel+1)
	}
}

type Table struct {
	pager       *Pager
	rootPageNum uint32
}

func (table *Table) execute(statement *Statement) ExecuteResult {
	switch statement.typ {
	case STATEMENT_INSERT:
		return table.executeInsert(statement)
	case STATEMENT_SELECT:
		return table.executeSelect()
	}
	panic("Error: unrecognized statement.")
}

func (table *Table) executeInsert(statement *Statement) ExecuteResult {
	node := LeafNode{table.pager.getPage(table.rootPageNum)}
	numCells := node.getNumCells()

	row := &statement.row
	keyToInsert := row.id
	cursor := table.find(keyToInsert)

	if cursor.cellNum < numCells {
		keyAtIndex := node.getKey(cursor.cellNum)
		if keyAtIndex == keyToInsert {
			return EXECUTE_DUPLICATE_KEY
		}
	}

	cursor.insertLeafNode(row.id, row)
	cursor = nil
	return EXECUTE_SUCCESS
}

func (table *Table) executeSelect() ExecuteResult {
	var row Row
	cursor := table.start()
	for !cursor.endOfTable {
		row.deserialize(cursor.value())
		fmt.Println(row)
		cursor.advance()
	}
	cursor = nil
	return EXECUTE_SUCCESS
}

func (table *Table) doMetaCommand(input string) MetaCommandResult {
	if input == ".exit" {
		table.close()
		os.Exit(0)
	} else if strings.Compare(input, ".btree") == 0 {
		fmt.Println("Tree:")
		table.pager.printTree(0, 0)
		return META_COMMAND_SUCCESS
	} else if strings.Compare(input, ".constants") == 0 {
		fmt.Println("Constants:")
		printConstants()
		return META_COMMAND_SUCCESS
	}
	return META_COMMAND_UNRECOGNIZED_COMMAND
}

func (table *Table) start() *Cursor {
	cursor := table.find(0)

	node := LeafNode{table.pager.getPage(cursor.pageNum)}
	numCells := node.getNumCells()
	cursor.endOfTable = (numCells == 0)

	return cursor
}

/*
Return the position of the given key.
If the key is not present, return the position
where it should be inserted
*/
func (table *Table) find(key uint32) *Cursor {
	rootPageNum := table.rootPageNum
	rootNode := LeafNode{table.pager.getPage(rootPageNum)}

	if rootNode.getNodeType() == NODE_LEAF {
		return table.findLeafNode(rootPageNum, key)
	} else {
		return table.findInternalNode(rootPageNum, key)
	}
}

func (table *Table) findLeafNode(pageNum, key uint32) *Cursor {
	node := LeafNode{table.pager.getPage(pageNum)}
	numCells := node.getNumCells()

	cursor := new(Cursor)
	cursor.table = table
	cursor.pageNum = pageNum

	// Binary search
	minIndex := uint32(0)
	onePastMaxIndex := numCells
	for onePastMaxIndex != minIndex {
		index := (minIndex + onePastMaxIndex) / 2
		keyAtIndex := node.getKey(index)
		if key == keyAtIndex {
			cursor.cellNum = index
			return cursor
		}
		if key < keyAtIndex {
			onePastMaxIndex = index
		} else {
			minIndex = index + 1
		}
	}

	cursor.cellNum = minIndex
	return cursor
}

func (table *Table) findInternalNode(pageNum, key uint32) *Cursor {
	node := LeafNode{table.pager.getPage(pageNum)}

	childIndex := node.findInternalNodeChild(key)
	childNum := node.getInternalNodeChild(childIndex)
	child := LeafNode{table.pager.getPage(childNum)}
	switch child.getNodeType() {
	case NODE_LEAF:
		return table.findLeafNode(childNum, key)
	case NODE_INTERNAL:
		return table.findInternalNode(childNum, key)
	}
	panic("Error: unrecognized node type.")
}

func (table *Table) createNewRoot(rightChildPageNum uint32) {
	/*
		Handle splitting the root.
		Old root copied to new page, becomes left child.
		Address of right child passed in.
		Re-initialize root page to contain the new root node.
		New root node points to two children.
	*/
	root := LeafNode{table.pager.getPage(table.rootPageNum)}
	leftChildPageNum := table.pager.getUnusedPageNum()
	leftChild := LeafNode{table.pager.getPage(leftChildPageNum)}

	/* Left child has data copied from old root */
	copy((*[PAGE_SIZE]byte)(leftChild.pointer)[:], (*[PAGE_SIZE]byte)(root.pointer)[:])
	leftChild.setNodeRoot(false)

	/* Root node is a new internal node with one key and two children */
	root.initializeInternalNode()
	root.setNodeRoot(true)
	root.setInternalNodeNumKeys(1)
	root.setInternalNodeChild(0, leftChildPageNum)
	leftChildMaxKey := leftChild.getNodeMaxKey()
	root.setInternalNodeKey(0, leftChildMaxKey)
	root.setInternalNodeRightChild(rightChildPageNum)

}

func (table *Table) insertInternalNode(parentPageNum, childPageNum uint32) {
	/*
		Add a new child/key pair to parent that corresponds to child
	*/
	parent := LeafNode{table.pager.getPage(parentPageNum)}
	child := LeafNode{table.pager.getPage(childPageNum)}
	childMaxKey := child.getNodeMaxKey()
	index := parent.findInternalNodeChild(childMaxKey)

	originalNumKeys := parent.getInternalNodeNumKeys()
	parent.setInternalNodeNumKeys(originalNumKeys + 1)

	if originalNumKeys >= INTERNAL_NODE_MAX_CELLS {
		fmt.Println("Need to implement splitting internal node")
		os.Exit(1)
	}

	rightChildPageNum := parent.getInternalNodeRightChild()
	rightChild := LeafNode{table.pager.getPage(rightChildPageNum)}

	if childMaxKey > rightChild.getNodeMaxKey() {
		/* Replace right child */
		parent.setInternalNodeChild(originalNumKeys, rightChildPageNum)
		parent.setInternalNodeKey(originalNumKeys, rightChild.getNodeMaxKey())
		parent.setInternalNodeRightChild(childPageNum)
	} else {
		for i := originalNumKeys; i > index; i-- {
			destination := parent.internalNodeCell(i)
			source := parent.internalNodeCell(i - 1)
			copy(((*[INTERNAL_NODE_CELL_SIZE]byte)(destination))[:],
				((*[INTERNAL_NODE_CELL_SIZE]byte)(source))[:])
		}
		parent.setInternalNodeChild(index, childPageNum)
		parent.setInternalNodeKey(index, childMaxKey)
	}
}

func (table *Table) close() {
	pager := table.pager

	for i := 0; i < int(pager.numPages); i++ {
		if pager.pages[i] == nil {
			continue
		}

		pager.flush(i)
		pager.pages[i] = nil
	}

	err := pager.file.Close()
	if err != nil {
		fmt.Println("Error closing db file.")
		os.Exit(1)
	}

	for i := range TABLE_MAX_PAGES {
		page := pager.pages[i]
		if page != nil {
			pager.pages[i] = nil
		}
	}
	pager = nil
	table = nil
}

func dbOpen(filename string) *Table {
	pager := pagerOpen(filename)

	table := new(Table)
	table.pager = pager
	table.rootPageNum = 0

	if pager.numPages == 0 {
		// New database file. Initialize page 0 as leaf node.
		rootNode := LeafNode{pager.getPage(0)}
		rootNode.initialize()
		rootNode.setNodeRoot(true)
	}

	return table
}

type Cursor struct {
	table      *Table
	pageNum    uint32
	cellNum    uint32
	endOfTable bool // Indicates a position one past the last element
}

func (cursor *Cursor) value() unsafe.Pointer {
	pageNum := cursor.pageNum
	page := LeafNode{cursor.table.pager.getPage(pageNum)}

	return page.value(cursor.cellNum)
}

func (cursor *Cursor) advance() {
	pageNum := cursor.pageNum
	node := LeafNode{cursor.table.pager.getPage(pageNum)}

	cursor.cellNum += 1
	if cursor.cellNum >= node.getNumCells() {
		/* Advance to next leaf node */
		nextPageNum := node.getNextLeaf()
		if nextPageNum == 0 {
			/* This was rightmost leaf */
			cursor.endOfTable = true
		} else {
			cursor.pageNum = nextPageNum
			cursor.cellNum = 0
		}
	}
}

func (cursor *Cursor) insertLeafNode(key uint32, value *Row) {
	node := LeafNode{cursor.table.pager.getPage(cursor.pageNum)}
	numCells := node.getNumCells()

	if numCells >= uint32(LEAF_NODE_MAX_CELLS) {
		// Node full
		cursor.splitAndInsertLeafNode(key, value)
		return
	}

	if cursor.cellNum < numCells {
		// Make room for new cell
		for i := numCells; i > cursor.cellNum; i-- {
			copy(((*[LEAF_NODE_CELL_SIZE]byte)(node.cell(i)))[:],
				((*[LEAF_NODE_CELL_SIZE]byte)(node.cell(i - 1)))[:])
		}
	}

	node.setNumCells(node.getNumCells() + 1)
	node.setKey(cursor.cellNum, key)
	value.serialize(node.value(cursor.cellNum))
}

func (cursor *Cursor) splitAndInsertLeafNode(key uint32, value *Row) {
	/*
		Create a new node and move half the cells over.
		Insert the new value in one of the two nodes.
		Update parent or create a new parent.
	*/
	oldNode := LeafNode{cursor.table.pager.getPage(cursor.pageNum)}
	oldMax := oldNode.getNodeMaxKey()
	newPageNum := cursor.table.pager.getUnusedPageNum()
	newNode := LeafNode{cursor.table.pager.getPage(newPageNum)}
	newNode.initialize()
	newNode.setParent(oldNode.getParent())
	newNode.setNextLeaf(oldNode.getNextLeaf())
	oldNode.setNextLeaf(newPageNum)
	/*
		All existing keys plus new key should be divided
		evenly between old (left) and new (right) nodes.
		Starting from the right, move each key to correct position.
	*/
	for idx := int32(LEAF_NODE_MAX_CELLS); idx >= 0; idx-- {
		i := uint32(idx)
		var destinationNode LeafNode
		if i >= uint32(LEAF_NODE_LEFT_SPLIT_COUNT) {
			destinationNode = newNode
		} else {
			destinationNode = oldNode
		}
		indexWithinNode := i % uint32(LEAF_NODE_LEFT_SPLIT_COUNT)
		destination := destinationNode.cell(indexWithinNode)

		if i == cursor.cellNum {
			value.serialize(destinationNode.value(indexWithinNode))
			destinationNode.setKey(indexWithinNode, key)
		} else if i > cursor.cellNum {
			copy(((*[LEAF_NODE_CELL_SIZE]byte)(destination))[:],
				((*[LEAF_NODE_CELL_SIZE]byte)(oldNode.cell(i - 1)))[:])
		} else {
			copy(((*[LEAF_NODE_CELL_SIZE]byte)(destination))[:],
				((*[LEAF_NODE_CELL_SIZE]byte)(oldNode.cell(i)))[:])
		}
	}

	/* Update cell count on both leaf nodes */
	oldNode.setNumCells(uint32(LEAF_NODE_LEFT_SPLIT_COUNT))
	newNode.setNumCells(uint32(LEAF_NODE_RIGHT_SPLIT_COUNT))

	if oldNode.isNodeRoot() {
		cursor.table.createNewRoot(newPageNum)
	} else {
		parentPageNum := oldNode.getParent()
		newMax := oldNode.getNodeMaxKey()
		parent := LeafNode{cursor.table.pager.getPage(parentPageNum)}

		parent.updateInternalNodeKey(oldMax, newMax)
		cursor.table.insertInternalNode(parentPageNum, newPageNum)
	}
}

type LeafNode struct {
	pointer unsafe.Pointer
}

// chang return type from uint32 to unsafe.Pointer
// possible misuse of unsafe.Pointer: Conversion of a uintptr back to Pointer is not valid in general.
func (node LeafNode) numCells() unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.pointer) + LEAF_NODE_NUM_CELLS_OFFSET)
}

func (node LeafNode) cell(cellNum uint32) unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.pointer) + LEAF_NODE_HEADER_SIZE + uintptr(cellNum)*LEAF_NODE_CELL_SIZE)
}

func (node LeafNode) key(cellNum uint32) unsafe.Pointer {
	return node.cell(cellNum)
}

func (node LeafNode) value(cellNum uint32) unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.cell(cellNum)) + LEAF_NODE_KEY_SIZE)
}

func (node LeafNode) internalNodeNumKeys() unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.pointer) + INTERNAL_NODE_NUM_KEYS_OFFSET)
}

func (node LeafNode) internalNodeRightChild() unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.pointer) + INTERNAL_NODE_RIGHT_CHILD_OFFSET)
}

func (node LeafNode) internalNodeCell(cellNum uint32) unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.pointer) + INTERNAL_NODE_HEADER_SIZE + uintptr(cellNum)*INTERNAL_NODE_CELL_SIZE)
}

func (node LeafNode) internalNodeChild(childNum uint32) unsafe.Pointer {
	numKeys := node.getInternalNodeNumKeys()
	if childNum > numKeys {
		fmt.Printf("Tried to access child_num %d > num_keys %d\n", childNum, numKeys)
		os.Exit(1)
		return nil
	} else if childNum == numKeys {
		return node.internalNodeRightChild()
	} else {
		return node.internalNodeCell(childNum)
	}
}

func (node LeafNode) internalNodeKey(keyNum uint32) unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.internalNodeCell(keyNum)) + INTERNAL_NODE_CHILD_SIZE)
}

func (node LeafNode) nextLeaf() unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.pointer) + LEAF_NODE_NEXT_LEAF_OFFSET)
}

func (node LeafNode) parent() unsafe.Pointer {
	return unsafe.Pointer(uintptr(node.pointer) + PARENT_POINTER_OFFSET)
}

func (node LeafNode) initialize() {
	node.setNodeType(NODE_LEAF)
	node.setNodeRoot(false)
	node.setNumCells(0)
	node.setNextLeaf(0)
}

func (node LeafNode) initializeInternalNode() {
	node.setNodeType(NODE_INTERNAL)
	node.setNodeRoot(false)
	node.setInternalNodeNumKeys(0)
}

func (node LeafNode) updateInternalNodeKey(oldKey, newKey uint32) {
	oldChildIndex := node.findInternalNodeChild(oldKey)
	node.setInternalNodeKey(oldChildIndex, newKey)
}

func (node LeafNode) findInternalNodeChild(key uint32) uint32 {
	/*
		Return the index of the child which should contain
		the given key.
	*/

	numKeys := node.getInternalNodeNumKeys()

	/* Binary search */
	minIndex := uint32(0)
	maxIndex := numKeys
	for minIndex != maxIndex {
		index := (minIndex + maxIndex) / 2
		keyToRight := node.getInternalNodeKey(index)
		if keyToRight >= key {
			maxIndex = index
		} else {
			minIndex = index + 1
		}
	}

	return minIndex
}

func (node LeafNode) getNodeMaxKey() uint32 {
	switch node.getNodeType() {
	case NODE_INTERNAL:
		return node.getInternalNodeKey(node.getInternalNodeNumKeys() - 1)
	case NODE_LEAF:
		return node.getKey(node.getNumCells() - 1)
	}
	panic("Error: unrecognized node type.")
}

func (node LeafNode) isNodeRoot() bool {
	value := node.getNodeValue(IS_ROOT_SIZE, IS_ROOT_OFFSET)
	if value != 0 {
		return true
	} else {
		return false
	}
}

func (node LeafNode) setNodeRoot(isRoot bool) {
	var isRootValue uint32
	if isRoot {
		isRootValue = 1
	} else {
		isRootValue = 0
	}
	node.setNodeValue(IS_ROOT_SIZE, IS_ROOT_OFFSET, isRootValue)
}

func (node LeafNode) getNumCells() uint32 {
	return byteOrder.Uint32(((*[LEAF_NODE_NUM_CELLS_SIZE]byte)(node.numCells()))[:])
}

func (node LeafNode) setNumCells(val uint32) {
	byteOrder.PutUint32(((*[LEAF_NODE_NUM_CELLS_SIZE]byte)(node.numCells()))[:], val)
}

func (node LeafNode) getKey(cellNum uint32) uint32 {
	return byteOrder.Uint32(((*[LEAF_NODE_KEY_SIZE]byte)(node.key(cellNum)))[:])
}

func (node LeafNode) setKey(cellNum uint32, val uint32) {
	byteOrder.PutUint32(((*[LEAF_NODE_KEY_SIZE]byte)(node.key(cellNum)))[:], val)
}

func (node LeafNode) getNodeType() NodeType {
	return NodeType(node.getNodeValue(NODE_TYPE_SIZE, NODE_TYPE_OFFSET))
}

func (node LeafNode) setNodeType(typ NodeType) {
	node.setNodeValue(NODE_TYPE_SIZE, NODE_TYPE_OFFSET, uint32(typ))
}

func (node LeafNode) getInternalNodeNumKeys() uint32 {
	return byteOrder.Uint32(((*[INTERNAL_NODE_NUM_KEYS_SIZE]byte)(node.internalNodeNumKeys()))[:])
}

func (node LeafNode) setInternalNodeNumKeys(val uint32) {
	byteOrder.PutUint32(((*[INTERNAL_NODE_NUM_KEYS_SIZE]byte)(node.internalNodeNumKeys()))[:], val)
}

func (node LeafNode) getInternalNodeRightChild() uint32 {
	return byteOrder.Uint32(((*[INTERNAL_NODE_RIGHT_CHILD_SIZE]byte)(node.internalNodeRightChild()))[:])
}

func (node LeafNode) setInternalNodeRightChild(val uint32) {
	byteOrder.PutUint32(((*[INTERNAL_NODE_RIGHT_CHILD_SIZE]byte)(node.internalNodeRightChild()))[:], val)
}

func (node LeafNode) getInternalNodeChild(childNum uint32) uint32 {
	return byteOrder.Uint32(((*[INTERNAL_NODE_CHILD_SIZE]byte)(node.internalNodeChild(childNum)))[:])
}

func (node LeafNode) setInternalNodeChild(childNum, val uint32) {
	byteOrder.PutUint32(((*[INTERNAL_NODE_CHILD_SIZE]byte)(node.internalNodeChild(childNum)))[:], val)
}

func (node LeafNode) getInternalNodeKey(keyNum uint32) uint32 {
	return byteOrder.Uint32(((*[INTERNAL_NODE_KEY_SIZE]byte)(node.internalNodeKey(keyNum)))[:])
}

func (node LeafNode) setInternalNodeKey(keyNum, val uint32) {
	byteOrder.PutUint32(((*[INTERNAL_NODE_KEY_SIZE]byte)(node.internalNodeKey(keyNum)))[:], val)
}

func (node LeafNode) getNextLeaf() uint32 {
	return byteOrder.Uint32(((*[LEAF_NODE_NEXT_LEAF_SIZE]byte)(node.nextLeaf()))[:])
}

func (node LeafNode) setNextLeaf(val uint32) {
	byteOrder.PutUint32(((*[LEAF_NODE_NEXT_LEAF_SIZE]byte)(node.nextLeaf()))[:], val)
}

func (node LeafNode) getParent() uint32 {
	return byteOrder.Uint32(((*[PARENT_POINTER_SIZE]byte)(node.parent()))[:])
}

func (node LeafNode) setParent(val uint32) {
	byteOrder.PutUint32(((*[PARENT_POINTER_SIZE]byte)(node.parent()))[:], val)
}

// generic methods, each node will correspond to one page
func (node LeafNode) getNodeValue(size, offset uintptr) uint32 {
	pointer := node.pointer
	if size <= 8 {
		return uint32(((*[PAGE_SIZE]byte)(pointer))[offset])
	} else if size <= 16 {
		return uint32(byteOrder.Uint16(((*[PAGE_SIZE]byte)(pointer))[offset : offset+16]))
	} else if size <= 32 {
		return byteOrder.Uint32(((*[PAGE_SIZE]byte)(pointer))[offset : offset+32])
	} else {
		return byteOrder.Uint32(((*[PAGE_SIZE]byte)(pointer))[offset : offset+size])
	}
}

func (node LeafNode) setNodeValue(size, offset uintptr, val uint32) {
	pointer := node.pointer
	if size <= 8 {
		((*[PAGE_SIZE]byte)(pointer))[offset] = uint8(val)
	} else if size <= 16 {
		byteOrder.PutUint16(((*[PAGE_SIZE]byte)(pointer))[offset:offset+16], uint16(val))
	} else if size <= 32 {
		byteOrder.PutUint32(((*[PAGE_SIZE]byte)(pointer))[offset:offset+32], val)
	} else {
		byteOrder.PutUint32(((*[PAGE_SIZE]byte)(pointer))[offset:offset+size], val)
	}
}

func printPrompt() {
	fmt.Print(PROMPT)
}

func printConstants() {
	fmt.Printf("ROW_SIZE: %d\n", ROW_SIZE)
	fmt.Printf("COMMON_NODE_HEADER_SIZE: %d\n", COMMON_NODE_HEADER_SIZE)
	fmt.Printf("LEAF_NODE_HEADER_SIZE: %d\n", LEAF_NODE_HEADER_SIZE)
	fmt.Printf("LEAF_NODE_CELL_SIZE: %d\n", LEAF_NODE_CELL_SIZE)
	fmt.Printf("LEAF_NODE_SPACE_FOR_CELLS: %d\n", LEAF_NODE_SPACE_FOR_CELLS)
	fmt.Printf("LEAF_NODE_MAX_CELLS: %d\n", LEAF_NODE_MAX_CELLS)
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("Must supply a database filename.")
		os.Exit(1)
	}
	filename := os.Args[1]
	table := dbOpen(filename)

	scanner := bufio.NewScanner(os.Stdin)
	for {
		printPrompt()
		if !scanner.Scan() {
			fmt.Println("Error reading input")
			os.Exit(1)
		}

		input := strings.TrimSpace(scanner.Text())
		if input == "" {
			continue
		}

		if input[0] == '.' {
			switch table.doMetaCommand(input) {
			case META_COMMAND_SUCCESS:
				continue
			case META_COMMAND_UNRECOGNIZED_COMMAND:
				fmt.Printf("Unrecognized command '%s'.\n", input)
				continue
			}
		}

		statement := new(Statement)
		prepareResult := statement.prepare(input)
		switch prepareResult {
		case PREPARE_SUCCESS:
		case PREPARE_NEGATIVE_ID:
			fmt.Println("ID must be positive.")
			continue
		case PREPARE_STRING_TOO_LONG:
			fmt.Println("String is too long.")
			continue
		case PREPARE_SYNTAX_ERROR:
			fmt.Println("Syntax error. Could not parse statement.")
			continue
		case PREPARE_UNRECOGNIZED_STATEMENT:
			fmt.Printf("Unrecognized keyword at start of '%s'.\n", input)
			continue
		}

		switch table.execute(statement) {
		case EXECUTE_SUCCESS:
			fmt.Println("Executed.")
		case EXECUTE_DUPLICATE_KEY:
			fmt.Println("Error: Duplicate key.")
		case EXECUTE_TABLE_FULL:
			fmt.Println("Error: Table full.")
		}
	}
}

func chooseByteOrder() binary.ByteOrder {
	b := uint16(0xff)                      // one byte
	if *(*byte)(unsafe.Pointer(&b)) == 0 { // in big-endian, msb would be stored at the lowest memory address, the 0xff value has been "truncated" to 0x00
		return binary.BigEndian
	} else {
		return binary.LittleEndian
	}
}
