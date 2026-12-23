package main

import (
	"github.com/xuboboo/AIOps/backend/internal/bastion"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("bastion", bastion.Configure) }
