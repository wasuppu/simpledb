package main

import (
	"bufio"
	"fmt"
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

type Table struct {
	numRows uint32
	pages   [TABLE_MAX_PAGES]unsafe.Pointer
}

func (table *Table) rowSlot(rowNum uint32) unsafe.Pointer {
	pageNum := rowNum / uint32(ROWS_PER_PAGE)
	page := table.pages[pageNum]
	if page == nil {
		bytes := make([]byte, PAGE_SIZE)
		page = unsafe.Pointer(&bytes[0])
		table.pages[pageNum] = page
	}

	rowoffset := rowNum % uint32(ROWS_PER_PAGE)
	byteoffset := rowoffset * uint32(ROW_SIZE)
	return unsafe.Pointer(uintptr(page) + uintptr(byteoffset))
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

	statement.row.serialize(table.rowSlot(table.numRows))
	table.numRows++

	return EXECUTE_SUCCESS
}

func (table *Table) executeSelect() ExecuteResult {
	var row Row
	for i := uint32(0); i < table.numRows; i++ {
		row.deserialize(table.rowSlot(i))
		fmt.Println(row)
	}
	return EXECUTE_SUCCESS
}

func doMetaCommand(input string) MetaCommandResult {
	if input == ".exit" {
		os.Exit(0)
	}
	return META_COMMAND_UNRECOGNIZED_COMMAND
}

func printPrompt() {
	fmt.Print(PROMPT)
}

func main() {
	table := new(Table)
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
			switch doMetaCommand(input) {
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
