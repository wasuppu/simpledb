package main

import (
	"bufio"
	"fmt"
	"os"
)

const PROMPT = "db > "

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

		if input == ".exit" {
			os.Exit(0)
		} else {
			fmt.Printf("Unrecognized command '%s'.\n", input)
		}
	}
}
