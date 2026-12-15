package controller

import (
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// GetCatalogHealth returns a read-only diagnostic report across channels,
// abilities, models, options, and capability contracts.
func GetCatalogHealth(c *gin.Context) {
	c.Header("Cache-Control", "private, no-store")
	report, err := model.CheckCatalogHealth(c.Request.Context())
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, report)
}
