package main

import (
	"github.com/xuboboo/AIOps/backend/internal/knowledge"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("knowledge", knowledge.Configure) }
