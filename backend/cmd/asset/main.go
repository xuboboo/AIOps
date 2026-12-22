package main

import (
	"github.com/xuboboo/AIOps/backend/internal/asset"
	"github.com/xuboboo/AIOps/backend/pkg/module"
)

func main() { module.Run("asset", asset.Configure) }
