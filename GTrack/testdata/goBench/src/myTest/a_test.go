package myTest

import (
	"testing"
)

func TestA(t *testing.T) {

	for i := 0; i < 10; i++ {

		go func() {
			println(i)
		}()
	}
}
