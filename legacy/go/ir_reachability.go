package main

import (
	"fmt"
	"strings"
)

// reachableIR computes the transitive closure of reachable function instances
// from entry. Nodes are full internal Qiu names; call edges come from verified
// IR instructions and explicit native C callback dependencies.
func reachableIR(entry string, funcs map[string]*decl, bodies map[string]*functionIR, callbacks map[string][]string) (map[string]bool, error) {
	seen := map[string]bool{entry: true}
	queue := []string{entry}
	for i := 0; i < len(queue); i++ {
		name := queue[i]
		d := funcs[name]
		if d == nil {
			return nil, fmt.Errorf("可达性错误：函数 %s 缺少声明", name)
		}
		if targets := callbacks[name]; len(targets) > 0 && d.start != nativeBody {
			return nil, fmt.Errorf("可达性错误：原生回调来源 %s 不是原生声明（目标 %s）", name, strings.Join(targets, ", "))
		}
		if d.start == nativeBody {
			if bodies[name] != nil {
				return nil, fmt.Errorf("可达性错误：原生声明 %s 不应具有 IR 函数体", name)
			}
			for _, target := range callbacks[name] {
				td := funcs[target]
				if td == nil {
					return nil, fmt.Errorf("可达性错误：原生函数 %s 的回调目标 %s 缺少声明", name, target)
				}
				if td.start == 0 || td.start == nativeBody {
					return nil, fmt.Errorf("可达性错误：原生函数 %s 的回调目标 %s 不是秋浪函数", name, target)
				}
				if bodies[target] == nil {
					return nil, fmt.Errorf("可达性错误：原生函数 %s 的回调目标 %s 缺少 IR 函数体", name, target)
				}
				if !seen[target] {
					seen[target] = true
					queue = append(queue, target)
				}
			}
			continue
		}
		if d.start <= 0 {
			return nil, fmt.Errorf("可达性错误：函数 %s 缺少可执行声明", name)
		}
		f := bodies[name]
		if f == nil {
			return nil, fmt.Errorf("可达性错误：函数 %s 缺少 IR 函数体", name)
		}
		for _, x := range f.code {
			if x.op != "call" {
				continue
			}
			target := x.callee
			if target == "" {
				return nil, fmt.Errorf("可达性错误：函数 %s 的调用缺少目标", name)
			}
			if funcs[target] == nil {
				return nil, fmt.Errorf("可达性错误：函数 %s 调用的 %s 缺少声明", name, target)
			}
			if !seen[target] {
				seen[target] = true
				queue = append(queue, target)
			}
		}
	}
	return seen, nil
}
