package errors

import (
	"GTrack/GTrack/tools/internal/lsp/types"
)

func _() {
	bob.Bob() //@complete(".")
	types.b   //@complete(" //", Bob_interface)
}
