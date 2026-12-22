package main

import (
	"github.com/xuboboo/AIOps/backend/internal/automation"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("automation", automation.Configure) }
