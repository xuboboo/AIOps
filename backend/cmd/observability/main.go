package main

import (
	"github.com/xuboboo/AIOps/backend/internal/observability"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("observability", observability.Configure) }
