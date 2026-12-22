package main

import (
	"github.com/xuboboo/AIOps/backend/internal/alert"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("alert", alert.Configure) }
