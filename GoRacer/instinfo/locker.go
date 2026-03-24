package instinfo

import "GoRacer/GoRacer/tools/go/ssa"

// This file defines primitive Locker and its operations
// Locker has similar definitions to Channel in channel.go
// They are used by the BMOC checker, not traditional checkers
// Locker includes Mutex and RWMutex, and doesn't handle RLock and RUnlock of RWMutex

// Define Locker
type Locker struct {
	Name    string
	Type    string
	Locks   []*LockOp
	Unlocks []*UnlockOp
	Pkg     string // Don't use *ssa.Package here! It's not reliable
	Value   ssa.Value

	Status string
}

func (w *Locker) AllOps() []LockerOp {
	var vecOp []LockerOp
	for _, lock := range w.Locks {
		vecOp = append(vecOp, lock)
	}
	for _, unlock := range w.Unlocks {
		vecOp = append(vecOp, unlock)
	}
	return vecOp
}

func (w *Locker) ModifyStatus(str string) {
	w.Status = str
}

// Define interface WaitGroupOp and its two implementations
//
//	Define WaitGroupOp
type LockerOp interface {
	Instr() ssa.Instruction
	Prim() *Locker
}

// Define AddOp
type LockOp struct {
	Name    string
	Inst    ssa.Instruction
	IsRLock bool
	IsDefer bool

	Parent *Locker
}

func (l *LockOp) Instr() ssa.Instruction {
	return l.Inst
}

func (l *LockOp) Prim() *Locker {
	return l.Parent
}

// Define DoneOp
type UnlockOp struct {
	Name      string
	Inst      ssa.Instruction
	IsRUnlock bool
	IsDefer   bool

	Parent *Locker
}

func (u *UnlockOp) Instr() ssa.Instruction {
	return u.Inst
}

func (u *UnlockOp) Prim() *Locker {
	return u.Parent
}

// A map from inst to its corresponding WaitGroupOp
var MapInst2LockerOp map[ssa.Instruction]LockerOp

func ClearLockerOpMap() {
	MapInst2LockerOp = make(map[ssa.Instruction]LockerOp)
}

func init() {
	MapInst2LockerOp = make(map[ssa.Instruction]LockerOp)
}
