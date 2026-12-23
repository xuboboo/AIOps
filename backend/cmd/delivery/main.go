package main

import (
	"github.com/xuboboo/AIOps/backend/internal/delivery"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("delivery", delivery.Configure) }
