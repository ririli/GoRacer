package main

import "sync"

type Counter struct{ n int }

func increment[T ~int](p *T) { *p++ }

func main() {
	c := new(Counter)
	var done sync.WaitGroup
	done.Add(2)
	go func() { defer done.Done(); increment(&c.n) }()
	go func() { defer done.Done(); increment(&c.n) }()
	done.Wait()
}
