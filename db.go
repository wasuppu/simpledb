package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

const PROMPT = "db > "

type MetaCommandResult int

const (
	META_COMMAND_SUCCESS MetaCommandResult = iota
	META_COMMAND_UNRECOGNIZED_COMMAND
)

type PrepareResult int

const (
	PREPARE_SUCCESS PrepareResult = iota
	PREPARE_UNRECOGNIZED_STATEMENT
)

type StatementType int

const (
	STATEMENT_INSERT StatementType = iota
	STATEMENT_SELECT
)

type Statement struct {
	typ StatementType
}

func prepareStatement(input string) (PrepareResult, *Statement) {
	statement := Statement{}
	if strings.HasPrefix(input, "insert") {
		statement.typ = STATEMENT_INSERT
		return PREPARE_SUCCESS, &statement
	}

	if strings.HasPrefix(input, "select") {
		statement.typ = STATEMENT_SELECT
		return PREPARE_SUCCESS, &statement
	}

	return PREPARE_UNRECOGNIZED_STATEMENT, nil
}

func executeStatement(statement *Statement) {
	switch statement.typ {
	case STATEMENT_INSERT:
		fmt.Println("This is where we would do an insert.")
	case STATEMENT_SELECT:
		fmt.Println("This is where we would do a select.")
	}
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
	scanner := bufio.NewScanner(os.Stdin)

	for {
		printPrompt()
		scanned := scanner.Scan()

		if !scanned {
			return
		}

		input := scanner.Text()

		if len(input) <= 0 {
			fmt.Println("Error reading input")
			os.Exit(1)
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
		prepareResult, statement := prepareStatement(input)
		switch prepareResult {
		case PREPARE_SUCCESS:
		case PREPARE_UNRECOGNIZED_STATEMENT:
			fmt.Printf("Unrecognized keyword at start of '%s'.\n", input)
			continue
		}
		executeStatement(statement)
		fmt.Println("Executed.")
	}
}
