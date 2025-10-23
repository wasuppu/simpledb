package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

var testdb = "test.db"

func removeDbFile() {
	if _, err := os.Stat(testdb); !os.IsNotExist(err) {
		os.Remove(testdb)
	}
}

func runScript(commands []string) []string {
	_, fileName, _, _ := runtime.Caller(0)
	dirpath := filepath.Dir(fileName)

	cmd := exec.Command("go", "run", dirpath, testdb)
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
	defer os.Remove(testdb)

	t.Run("inserts and retrieves a row", func(t *testing.T) {
		removeDbFile()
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
		removeDbFile()
		var script []string
		for i := 1; i <= 1401; i++ {
			script = append(script, fmt.Sprintf("insert %d user%d person%d@example.com", i, i, i))
		}
		script = append(script, ".exit")
		result := runScript(script)
		expect := []string{
			"db > Executed.",
			"db > Need to implement splitting internal node",
			"exit status 1",
			"",
		}

		if !reflect.DeepEqual(result[len(result)-4:], expect) {
			t.FailNow()
		}

		t.Logf("the capacity of table is %d\b", len(result)-3)
	})

	t.Run("allows inserting strings that are the maximum length", func(t *testing.T) {
		removeDbFile()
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
		removeDbFile()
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
		removeDbFile()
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

	t.Run("keeps data after closing connection", func(t *testing.T) {
		removeDbFile()
		result1 := runScript([]string{
			"insert 1 user1 person1@example.com",
			".exit",
		})
		expect1 := []string{
			"db > Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result1, expect1) {
			t.FailNow()
		}

		result2 := runScript([]string{
			"select",
			".exit",
		})

		expect2 := []string{
			"db > (1, user1, person1@example.com)",
			"Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result2, expect2) {
			t.FailNow()
		}
	})

	t.Run("allows printing out the structure of a one-node btree", func(t *testing.T) {
		removeDbFile()
		ords := []int{3, 1, 2}
		var script []string
		for _, ord := range ords {
			script = append(script, fmt.Sprintf("insert %d user%d person%d@example.com", ord, ord, ord))
		}
		script = append(script, []string{
			".btree",
			".exit",
		}...)
		result := runScript(script)
		expect := []string{
			"db > Executed.",
			"db > Executed.",
			"db > Executed.",
			"db > Tree:",
			"- leaf (size 3)",
			"  - 1",
			"  - 2",
			"  - 3",
			"db > ",
		}
		if !reflect.DeepEqual(result, expect) {
			t.FailNow()
		}
	})

	t.Run("allows printing out the structure of a 3-leaf-node btree", func(t *testing.T) {
		removeDbFile()
		var script []string
		for i := 1; i <= 14; i++ {
			script = append(script, fmt.Sprintf("insert %d user%d person%d@example.com", i, i, i))
		}

		script = append(script, []string{
			".btree",
			fmt.Sprintf("insert %d user%d person%d@example.com", 15, 15, 15),
			".exit",
		}...)
		result := runScript(script)
		expect := []string{
			"db > Tree:",
			"- internal (size 1)",
			"  - leaf (size 7)",
			"    - 1",
			"    - 2",
			"    - 3",
			"    - 4",
			"    - 5",
			"    - 6",
			"    - 7",
			"  - key 7",
			"  - leaf (size 7)",
			"    - 8",
			"    - 9",
			"    - 10",
			"    - 11",
			"    - 12",
			"    - 13",
			"    - 14",
			"db > Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result[14:], expect) {
			t.FailNow()
		}
	})

	t.Run("prints constants", func(t *testing.T) {
		removeDbFile()
		script := []string{
			".constants",
			".exit",
		}
		result := runScript(script)
		expect := []string{
			"db > Constants:",
			"ROW_SIZE: 291",
			"COMMON_NODE_HEADER_SIZE: 6",
			"LEAF_NODE_HEADER_SIZE: 14",
			"LEAF_NODE_CELL_SIZE: 295",
			"LEAF_NODE_SPACE_FOR_CELLS: 4082",
			"LEAF_NODE_MAX_CELLS: 13",
			"db > ",
		}
		if !reflect.DeepEqual(result, expect) {
			t.FailNow()
		}
	})

	t.Run("prints an error message if there is a duplicate id", func(t *testing.T) {
		removeDbFile()
		script := []string{
			"insert 1 user1 person1@example.com",
			"insert 1 user1 person1@example.com",
			"select",
			".exit",
		}
		result := runScript(script)
		expect := []string{
			"db > Executed.",
			"db > Error: Duplicate key.",
			"db > (1, user1, person1@example.com)",
			"Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result, expect) {
			t.FailNow()
		}
	})

	t.Run("prints all rows in a multi-level tree", func(t *testing.T) {
		removeDbFile()
		var script []string
		for i := 1; i <= 15; i++ {
			script = append(script, fmt.Sprintf("insert %d user%d person%d@example.com", i, i, i))
		}

		script = append(script, "select")
		script = append(script, ".exit")

		result := runScript(script)
		expect := []string{
			"db > (1, user1, person1@example.com)",
			"(2, user2, person2@example.com)",
			"(3, user3, person3@example.com)",
			"(4, user4, person4@example.com)",
			"(5, user5, person5@example.com)",
			"(6, user6, person6@example.com)",
			"(7, user7, person7@example.com)",
			"(8, user8, person8@example.com)",
			"(9, user9, person9@example.com)",
			"(10, user10, person10@example.com)",
			"(11, user11, person11@example.com)",
			"(12, user12, person12@example.com)",
			"(13, user13, person13@example.com)",
			"(14, user14, person14@example.com)",
			"(15, user15, person15@example.com)",
			"Executed.",
			"db > ",
		}
		if !reflect.DeepEqual(result[15:], expect) {
			t.FailNow()
		}
	})

	t.Run("allows printing out the structure of a 4-leaf-node btree", func(t *testing.T) {
		removeDbFile()
		script := []string{
			"insert 18 user18 person18@example.com",
			"insert 7 user7 person7@example.com",
			"insert 10 user10 person10@example.com",
			"insert 29 user29 person29@example.com",
			"insert 23 user23 person23@example.com",
			"insert 4 user4 person4@example.com",
			"insert 14 user14 person14@example.com",
			"insert 30 user30 person30@example.com",
			"insert 15 user15 person15@example.com",
			"insert 26 user26 person26@example.com",
			"insert 22 user22 person22@example.com",
			"insert 19 user19 person19@example.com",
			"insert 2 user2 person2@example.com",
			"insert 1 user1 person1@example.com",
			"insert 21 user21 person21@example.com",
			"insert 11 user11 person11@example.com",
			"insert 6 user6 person6@example.com",
			"insert 20 user20 person20@example.com",
			"insert 5 user5 person5@example.com",
			"insert 8 user8 person8@example.com",
			"insert 9 user9 person9@example.com",
			"insert 3 user3 person3@example.com",
			"insert 12 user12 person12@example.com",
			"insert 27 user27 person27@example.com",
			"insert 17 user17 person17@example.com",
			"insert 16 user16 person16@example.com",
			"insert 13 user13 person13@example.com",
			"insert 24 user24 person24@example.com",
			"insert 25 user25 person25@example.com",
			"insert 28 user28 person28@example.com",
			".btree",
			".exit",
		}
		result := runScript(script)
		expect := []string{
			"db > Tree:",
			"- internal (size 3)",
			"  - leaf (size 7)",
			"    - 1",
			"    - 2",
			"    - 3",
			"    - 4",
			"    - 5",
			"    - 6",
			"    - 7",
			"  - key 7",
			"  - leaf (size 8)",
			"    - 8",
			"    - 9",
			"    - 10",
			"    - 11",
			"    - 12",
			"    - 13",
			"    - 14",
			"    - 15",
			"  - key 15",
			"  - leaf (size 7)",
			"    - 16",
			"    - 17",
			"    - 18",
			"    - 19",
			"    - 20",
			"    - 21",
			"    - 22",
			"  - key 22",
			"  - leaf (size 8)",
			"    - 23",
			"    - 24",
			"    - 25",
			"    - 26",
			"    - 27",
			"    - 28",
			"    - 29",
			"    - 30",
			"db > ",
		}
		if !reflect.DeepEqual(result[30:], expect) {
			t.FailNow()
		}
	})

}
