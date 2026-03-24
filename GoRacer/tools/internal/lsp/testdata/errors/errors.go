package errors

import (
	"GoRacer/GoRacer/tools/internal/lsp/types"
)

func _() {
	bob.Bob() //@complete(".")
	types.b   //@complete(" //", Bob_interface)
}
