package controllers

import (
	"errors"
	"net/http"

	"go-admin/app/service"
	"go-admin/app/utils/tenanthelper"

	"github.com/gin-gonic/gin"
)

// unlockUserLoginRequest 接收目标账号 ID。
// 创建时间：2026-12-11 14:31 +08:00
type unlockUserLoginRequest struct {
	ID uint `json:"id" binding:"required"`
}

// UnlockLogin 清除当前管理员有权操作的账号的登录锁定状态。
// 创建时间：2026-12-11 14:31 +08:00
func (uc *UserController) UnlockLogin(c *gin.Context) {
	var req unlockUserLoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		uc.FailAndAbort(c, "请输入有效的账号 ID", nil)
	}
	err := service.UnlockUserLogin(c.Request.Context(), req.ID, tenanthelper.TenantScope(c))
	switch {
	case errors.Is(err, service.ErrManagedUserNotFound):
		uc.FailAndAbort(c, err.Error(), nil, http.StatusNotFound)
	case err != nil:
		uc.FailAndAbort(c, "解除登录锁定失败", err, http.StatusInternalServerError)
	}
	uc.SuccessWithMessage(c, "已解除登录锁定")
}
