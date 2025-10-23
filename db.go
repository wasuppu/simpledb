package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unsafe"
)

const PROMPT = "db > "

type ExecuteResult int

const (
	EXECUTE_SUCCESS ExecuteResult = iota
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
	ROW_SIZE        = unsafe.Sizeof(Row{})
)

const (
	PAGE_SIZE       = 4096
	TABLE_MAX_PAGES = 100
	ROWS_PER_PAGE   = PAGE_SIZE / ROW_SIZE
	TABLE_MAX_ROWS  = ROWS_PER_PAGE * TABLE_MAX_PAGES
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

	return &Pager{file: file, fileLength: fileInfo.Size()}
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
	}

	return pager.pages[pageNum]
}

func (pager *Pager) flush(pageNum int, size int) {
	if pager.pages[pageNum] == nil {
		fmt.Println("Tried to flush null page.")
		os.Exit(1)
	}

	_, err := pager.file.Seek(int64(pageNum*size), io.SeekStart)
	if err != nil {
		fmt.Printf("Error seeking: %s\n", err)
		os.Exit(1)
	}

	t := (*[PAGE_SIZE]byte)(pager.pages[pageNum])[:size]
	_, err = pager.file.Write(t)

	if err != nil {
		fmt.Printf("Error writing: %s\n", err)
		os.Exit(1)
	}
}

type Table struct {
	pager   *Pager
	numRows uint32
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
	if table.numRows >= uint32(TABLE_MAX_ROWS) {
		return EXECUTE_TABLE_FULL
	}

	cursor := table.end()

	statement.row.serialize(cursor.value())
	table.numRows++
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
	}
	return META_COMMAND_UNRECOGNIZED_COMMAND
}

func (table *Table) start() *Cursor {
	cursor := new(Cursor)
	cursor.table = table
	cursor.rowNum = 0
	cursor.endOfTable = (table.numRows == 0)
	return cursor
}

func (table *Table) end() *Cursor {
	cursor := new(Cursor)
	cursor.table = table
	cursor.rowNum = table.numRows
	cursor.endOfTable = true
	return cursor
}

func (table *Table) close() {
	pager := table.pager
	numFullPages := table.numRows / uint32(ROWS_PER_PAGE)

	for i := 0; i < int(numFullPages); i++ {
		if pager.pages[i] == nil {
			continue
		}

		pager.flush(i, PAGE_SIZE)
		pager.pages[i] = nil
	}

	numAdditionalRows := table.numRows % uint32(ROWS_PER_PAGE)
	if numAdditionalRows > 0 {
		pageNum := numFullPages
		if pager.pages[pageNum] != nil {
			pager.flush(int(pageNum), int(numAdditionalRows)*int(ROW_SIZE))

			pager.pages[pageNum] = nil
		}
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
	numRows := pager.fileLength / int64(ROW_SIZE)

	return &Table{pager: pager, numRows: uint32(numRows)}
}

type Cursor struct {
	table      *Table
	rowNum     uint32
	endOfTable bool // Indicates a position one past the last element
}

func (cursor *Cursor) value() unsafe.Pointer {
	rowNum := cursor.rowNum
	pageNum := rowNum / uint32(ROWS_PER_PAGE)
	page := cursor.table.pager.getPage(pageNum)

	rowoffset := rowNum % uint32(ROWS_PER_PAGE)
	byteoffset := rowoffset * uint32(ROW_SIZE)
	return unsafe.Pointer(uintptr(page) + uintptr(byteoffset))
}

func (cursor *Cursor) advance() {
	cursor.rowNum += 1
	if cursor.rowNum >= cursor.table.numRows {
		cursor.endOfTable = true
	}
}

func printPrompt() {
	fmt.Print(PROMPT)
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
		case EXECUTE_TABLE_FULL:
			fmt.Println("Error: Table full.")
		}
	}
}
