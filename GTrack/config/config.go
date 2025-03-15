package config

// Dangerous thresholds: these thresholds prevents the checker or part of the checker from timeout
//
//	if these thresholds are reached, must print "!!!!" and a warning to the terminal
const MaxDeadlineSecond = 25200 // 100 h
const BoolGiveUpWhenMaxLayerIsReached = true

// GoBench
//const MaxLcaLayer = 15 // The maximum caller-callee layers when updating dependency map and finding LCA (The Lowest Common Ancestor)
//const MaxDepth = 15
//const BoolGiveUpWhenCallGraphIsInaccurate = false

// Real-World
//const MaxLcaLayer = 7 // The maximum caller-callee layers when updating dependency map and finding LCA (The Lowest Common Ancestor)
//const MaxDepth = 7
//const BoolGiveUpWhenCallGraphIsInaccurate = true

const PointerConsiderReflection = false //change
const MaxRecursiveCount = 5000

// Parameters used to tune only the checkers/structfield checker

const StructRatio float32 = 0.5
const StructFpRatio float32 = 0.5
const StructFpLayer int = 6
