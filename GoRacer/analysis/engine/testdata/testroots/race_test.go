package testroots

import "testing"

var shared int

func TestA(t *testing.T) { t.Parallel(); shared++ }
func TestB(t *testing.T) { t.Parallel(); shared++ }
