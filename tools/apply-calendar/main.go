// Run once from the Personal Portal root: go run ./tools/apply-calendar
// This intentionally makes one surgical change to main.go and never replaces it.
package main

import (
	"bytes"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"strings"
)

func main() {
	const filename = "main.go"
	data, err := os.ReadFile(filename)
	if err != nil {
		panic(err)
	}
	if strings.Contains(string(data), "registerCalendar(db, auth)") {
		fmt.Println("Календарь уже зарегистрирован в main.go — изменений нет")
		return
	}
	needle := []byte("registerDashboard(auth)")
	if bytes.Count(data, needle) != 1 {
		panic("main.go: не удалось однозначно найти registerDashboard(auth); файл не изменён")
	}
	updated := bytes.Replace(data, needle, []byte("registerDashboard(auth)\n\tregisterCalendar(db, auth)"), 1)
	if _, err := parser.ParseFile(token.NewFileSet(), filename, updated, 0); err != nil {
		panic(fmt.Errorf("ошибка синтаксиса после правки: %w", err))
	}
	if err := os.WriteFile(filename, updated, 0644); err != nil {
		panic(err)
	}
	fmt.Println("В main.go добавлена регистрация календаря")
}
