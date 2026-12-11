package controllers

import (
	"errors"
	"net/http"

	"go-admin/app/service"
	"go-admin/app/utils/tenanthelper"

	"github.com/gin-gonic/gin"
)

// userGoogleBindingRequest 接收目标账号 ID 及是否已确认换绑。
// 创建时间：2026-12-11 13:40 +08:00
// 修改时间：2026-12-11 13:55 +08:00
type userGoogleBindingRequest struct {
	ID     uint `json:"id" binding:"required"`
	Rebind bool `json:"rebind"`
}

// userGoogleQRCodesRequest 接收当前页需要显示二维码的账号 ID。
// 创建时间：2026-12-11 14:02 +08:00
type userGoogleQRCodesRequest struct {
	IDs []uint `json:"ids" binding:"required,min=1,max=100,dive,gt=0"`
}

// BindGoogle 完成账号的绑定或换绑，并返回供验证器扫描的链接。
// 创建时间：2026-12-11 13:40 +08:00
// 修改时间：2026-12-11 14:31 +08:00
func (uc *UserController) BindGoogle(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var req userGoogleBindingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		uc.FailAndAbort(c, "请输入有效的绑定参数", nil)
	}

	setup, err := service.BindUserGoogle(c.Request.Context(), req.ID, req.Rebind, tenanthelper.TenantScope(c))
	switch {
	case errors.Is(err, service.ErrManagedUserNotFound):
		uc.FailAndAbort(c, err.Error(), nil, http.StatusNotFound)
	case errors.Is(err, service.ErrGoogleBindingChanged):
		uc.FailAndAbort(c, err.Error(), nil, http.StatusConflict)
	case err != nil:
		uc.FailAndAbort(c, "操作谷歌验证器失败", err, http.StatusInternalServerError)
	}
	uc.Success(c, setup)
}

// GoogleQRCodes 返回有权管理的已绑定账号的二维码数据，禁止缓存响应。
// 创建时间：2026-12-11 14:02 +08:00
func (uc *UserController) GoogleQRCodes(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	var req userGoogleQRCodesRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		uc.FailAndAbort(c, "请输入有效的账号列表", nil)
	}
	codes, err := service.ListUserGoogleQRCodes(c.Request.Context(), req.IDs, tenanthelper.TenantScope(c))
	if err != nil {
		uc.FailAndAbort(c, "查询谷歌验证器二维码失败", err, http.StatusInternalServerError)
	}
	uc.Success(c, codes)
}
