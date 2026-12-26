package main

import (
	"fmt"
	"strconv"
)

type Record struct {
	text string
	id   int
}

func label(n int) string {
	return "slot-" + strconv.Itoa(n)
}

func makeRecord(n int) Record {
	return Record{text: label(n), id: n}
}

func width(text string) int {
	return len(text)
}

func main() {
	total := 0
	for i := 0; i < 2000000; i++ {
		item := makeRecord(i)
		saved := item
		item.text = "updated"
		total += width(saved.text) + saved.id + len(item.text)
	}
	fmt.Println(total)
}
