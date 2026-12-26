package main

import (
	"encoding/json"
	"fmt"
)

type Item struct {
	ID    int    `json:"id"`
	Label string `json:"label"`
}

type Document struct {
	Name   string `json:"name"`
	Scores []int  `json:"scores"`
	Date   string `json:"date"`
	Items  []Item `json:"items"`
}

func main() {
	doc := `{"name":"  qiu lang  ","scores":[81,100,77,65],"date":"2024-02-29","items":[{"id":1,"label":"alpha"},{"id":2,"label":"beta"}]}`
	raw := []byte(doc)
	total := 0
	for i := 0; i < 20000; i++ {
		valid := json.Valid(raw)
		var d Document
		if err := json.Unmarshal(raw, &d); err != nil {
			panic(err)
		}
		total += len(d.Name) + d.Scores[0] + d.Items[1].ID + len(d.Items[1].Label)
		if valid {
			total++
		}
	}
	fmt.Println(total)
}
