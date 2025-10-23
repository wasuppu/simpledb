package main

import (
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func runScript(commands []string) []string {
	_, fileName, _, _ := runtime.Caller(0)
	dirpath := filepath.Dir(fileName)

	cmd := exec.Command("go", "run", dirpath)
	stdin, _ := cmd.StdinPipe()
	defer stdin.Close()

	for _, command := range commands {
		io.WriteString(stdin, command+"\n")
	}

	// Read entire output
	rawOutput, _ := cmd.CombinedOutput()
	return strings.Split(string(rawOutput), "\n")
}

func TestDB(t *testing.T) {
	t.Run("inserts and retrieves a row", func(t *testing.T) {
		result := runScript([]string{
			"insert 1 user1 person1@example.com",
			"select",
			".exit",
		})
		expect := []string{
			"db > Executed.",
			"db > (1, user1, person1@example.com)",
			"Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result, expect) {
			t.FailNow()
		}
	})

	t.Run("prints error message when table is full", func(t *testing.T) {
		var script []string
		for i := 0; i <= int(TABLE_MAX_ROWS); i++ {
			script = append(script, fmt.Sprintf("insert %d user%d person%d@example.com", i, i, i))
		}
		script = append(script, ".exit")
		result := runScript(script)
		if result[len(script)-2] != "db > Error: Table full." {
			t.FailNow()
		}
	})

	t.Run("allows inserting strings that are the maximum length", func(t *testing.T) {
		longUsername := strings.Repeat("a", COLUMN_USERNAME_SIZE)
		longEmail := strings.Repeat("a", COLUMN_EMAIL_SIZE)
		script := []string{
			fmt.Sprintf("insert 1 %s %s", longUsername, longEmail),
			"select",
			".exit",
		}
		result := runScript(script)
		expect := []string{
			"db > Executed.",
			fmt.Sprintf("db > (1, %s, %s)", longUsername, longEmail),
			"Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result, expect) {
			t.FailNow()
		}
	})

	t.Run("prints error message if strings are too long", func(t *testing.T) {
		longUsername := strings.Repeat("a", COLUMN_USERNAME_SIZE+1)
		longEmail := strings.Repeat("a", COLUMN_EMAIL_SIZE+1)
		script := []string{
			fmt.Sprintf("insert 1 %s %s", longUsername, longEmail),
			"select",
			".exit",
		}
		result := runScript(script)
		expect := []string{
			"db > String is too long.",
			"db > Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result, expect) {
			t.FailNow()
		}
	})

	t.Run("prints an error message if id is negative", func(t *testing.T) {
		script := []string{
			"insert -1 cstack foo@bar.com",
			"select",
			".exit",
		}
		result := runScript(script)
		expect := []string{
			"db > ID must be positive.",
			"db > Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result, expect) {
			t.FailNow()
		}
	})
}
