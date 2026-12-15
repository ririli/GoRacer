package main

import "sync"

func main() {
	var x int
	var done sync.WaitGroup
	done.Add(1)
	go func() { defer done.Done(); x = 42 }()
	done.Wait()
	println(x)
}
