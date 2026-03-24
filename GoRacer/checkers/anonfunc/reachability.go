package anonfunc

import (
	"GoRacer/GoRacer/tools/go/ssa"
)

// BlockReachability it contains
// 1. Reachability to express that whether a block can reach another block,
// 2. BlockNum to show the number of Blocks
type BlockReachability struct {
	Reachability []bool
	BlockNum     int
}

func IsPotentiallyReachableInst(lhs ssa.Instruction, rhs ssa.Instruction, blockReachability BlockReachability) (bool, ok bool) {

	if lhs.Block() == rhs.Block() {
		indexLhs := -1
		indexRhs := -1

		for index, ins := range lhs.Block().Instrs {
			if ins == lhs {
				indexLhs = index
			} else if ins == rhs {
				indexRhs = index
			}
			if indexLhs != -1 && indexRhs != -1 {
				return indexLhs < indexRhs, true
			}
		}
		return false, false
	} else {
		return IsPotentiallyReachableBlocks(lhs.Block(), rhs.Block(), blockReachability), true
	}
}

func IsPotentiallyReachableBlocks(lhs *ssa.BasicBlock, rhs *ssa.BasicBlock, blockReachability BlockReachability) bool {
	if blockReachability.BlockNum*lhs.Index+rhs.Index >= len(blockReachability.Reachability) {
		return false
	}
	return blockReachability.Reachability[blockReachability.BlockNum*lhs.Index+rhs.Index]
}

// MapReachableBlocks get the reachable Blocks, which from one Block to other Blocks
// It's creation is based on SSA.
func MapReachableBlocks(aFunc *ssa.Function) BlockReachability {
	blockNum := len(aFunc.Blocks)
	reachable := make([]bool, blockNum*blockNum)

	for _, b := range aFunc.Blocks {
		for _, succ := range b.Succs {
			reachable[blockNum*b.Index+succ.Index] = true
		}
	}

	for k := 0; k < blockNum; k++ {
		for i := 0; i < blockNum; i++ {
			for j := 0; j < blockNum; j++ {
				if reachable[blockNum*i+j] == false {
					if reachable[blockNum*i+k] == true && reachable[blockNum*k+j] == true {
						reachable[blockNum*i+j] = true
					}
				}
			}
		}
	}

	return BlockReachability{reachable, blockNum}
}
