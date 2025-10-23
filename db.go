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

/* Leaf Node Header Layout */
const (
	LEAF_NODE_NUM_CELLS_SIZE   = unsafe.Sizeof(uint32(0))
	LEAF_NODE_NUM_CELLS_OFFSET = COMMON_NODE_HEADER_SIZE
	LEAF_NODE_HEADER_SIZE      = COMMON_NODE_HEADER_SIZE + LEAF_NODE_NUM_CELLS_SIZE
)

/* Leaf Node Body Layout */
const (
	LEAF_NODE_KEY_SIZE        = unsafe.Sizeof(uint32(0))
	LEAF_NODE_KEY_OFFSET      = 0
	LEAF_NODE_VALUE_SIZE      = ROW_SIZE
	LEAF_NODE_VALUE_OFFSET    = LEAF_NODE_KEY_OFFSET + LEAF_NODE_KEY_SIZE
	LEAF_NODE_CELL_SIZE       = LEAF_NODE_KEY_SIZE + LEAF_NODE_VALUE_SIZE
	LEAF_NODE_SPACE_FOR_CELLS = PAGE_SIZE - LEAF_NODE_HEADER_SIZE
	LEAF_NODE_MAX_CELLS       = LEAF_NODE_SPACE_FOR_CELLS / LEAF_NODE_CELL_SIZE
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

	if numCells >= uint32(LEAF_NODE_MAX_CELLS) {
		return EXECUTE_TABLE_FULL
	}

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
		fmt.Print(LeafNode{table.pager.getPage(0)})
		return META_COMMAND_SUCCESS
	} else if strings.Compare(input, ".constants") == 0 {
		fmt.Println("Constants:")
		printConstants()
		return META_COMMAND_SUCCESS
	}
	return META_COMMAND_UNRECOGNIZED_COMMAND
}

func (table *Table) start() *Cursor {
	cursor := new(Cursor)
	cursor.table = table
	cursor.pageNum = table.rootPageNum
	cursor.cellNum = 0

	rootNode := LeafNode{table.pager.getPage(table.rootPageNum)}
	numCells := rootNode.getNumCells()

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
		fmt.Println("Need to implement searching an internal node")
		os.Exit(1)
	}
	return nil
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

	for i := 0; i < TABLE_MAX_PAGES; i++ {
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
		cursor.endOfTable = true
	}
}

func (cursor *Cursor) insertLeafNode(key uint32, value *Row) {
	node := LeafNode{cursor.table.pager.getPage(cursor.pageNum)}
	numCells := node.getNumCells()

	if numCells >= uint32(LEAF_NODE_MAX_CELLS) {
		// Node full
		fmt.Println("Need to implement splitting a leaf node.")
		os.Exit(1)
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

type LeafNode struct {
	pointer unsafe.Pointer
}

// change return type from uint32 to unsafe.Pointer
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

func (node LeafNode) initialize() {
	node.setNodeType(NODE_LEAF)
	node.setNumCells(0)
}

func (node LeafNode) String() string {
	str := ""
	numCells := node.getNumCells()
	str += fmt.Sprintf("leaf (size %d)\n", numCells)
	for i := range numCells {
		key := node.getKey(i)
		str += fmt.Sprintf("  - %d : %d\n", i, key)
	}
	return str
}

func (node LeafNode) getNumCells() uint32 {
	return byteOrder.Uint32(((*[LEAF_NODE_NUM_CELLS_SIZE]byte)(node.numCells()))[:])
}

func (node LeafNode) setNumCells(val uint32) {
	byteOrder.PutUint32(((*[LEAF_NODE_NUM_CELLS_SIZE]byte)(node.numCells()))[:], val)
}

func (node LeafNode) getKey(cellNum uint32) uint32 {
	pointer := node.key(cellNum)
	return byteOrder.Uint32(((*[LEAF_NODE_KEY_SIZE]byte)(pointer))[:])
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
