package main

import (
	"github.com/xuboboo/AIOps/backend/internal/itsm"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("itsm", itsm.Configure) }
