package main

import "fmt"

func main() {
	n := 500000
	xs := []int{}
	table := map[int]int{}
	for i := 0; i < n; i++ {
		xs = append(xs, i)
		table[i] = i * 3
	}
	total := 0
	for i := 0; i < n; i++ {
		total += xs[i] + table[i]
	}
	xs[0] = 7
	table[0] = 11
	fmt.Println(total + xs[0] + table[0])
}
