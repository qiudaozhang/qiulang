package main

import (
	"fmt"
	"strconv"
	"strings"
)

func main() {
	base := "  alpha,beta,gamma,delta,epsilon,zeta,eta,theta  "
	total := 0
	for i := 0; i < 100000; i++ {
		line := strings.TrimSpace(base)
		parts := strings.Split(line, ",")
		joined := strings.Join(parts, "|")
		upper := strings.ToUpper(joined)
		replaced := strings.ReplaceAll(upper, "ALPHA", "A")
		n, _ := strconv.Atoi("12345")
		total += len(replaced) + len(parts) + n
	}
	fmt.Println(total)
}
