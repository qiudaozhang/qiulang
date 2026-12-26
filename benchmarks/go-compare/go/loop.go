package main

import "fmt"

func main() {
	var slots [256]int
	sum := 0
	for i := 0; i < 50000000; i++ {
		index := i % 256
		value := slots[index] + 1
		slots[index] = value
		sum += value
	}
	fmt.Println(sum)
}
