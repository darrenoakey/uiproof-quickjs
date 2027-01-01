package vm

import "github.com/darrenoakey/uiproof-quickjs/internal/bytecode"

func init() {
	regTable[bytecode.RGetGlobalInstanceOf] = rhGetGlobal
	regSlowTable[bytecode.RGetGlobalInstanceOf] = rsGetGlobal
}
