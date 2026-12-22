package main

import (
	"github.com/xuboboo/AIOps/backend/internal/aiops"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("aiops", aiops.Configure) }
