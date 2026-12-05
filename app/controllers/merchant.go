package controllers

import (
	"go-admin/app/models"
	"go-admin/app/utils/common"
	"strconv"

	"github.com/gin-gonic/gin"
)

// MerchantController 商户设置。只有 admin 和 t001 可以调用。
type MerchantController struct {
	Common
}

func NewMerchantController() *MerchantController {
	return &MerchantController{}
}

func (m MerchantController) allow(c *gin.Context) bool {
	claims := common.GetClaims(c)
	if claims == nil || !common.IsMerchantAdmin(claims.Username) {
		m.FailAndAbort(c, "无权访问商户设置", nil)
		return false
	}
	return true
}

func (m MerchantController) List(c *gin.Context) {
	if !m.allow(c) {
		return
	}
	page, _ := strconv.Atoi(c.DefaultQuery("pageNum", "1"))
	size, _ := strconv.Atoi(c.DefaultQuery("pageSize", "10"))
	list, total, err := models.ListMerchants(c, c.Query("mc"), page, size)
	if err != nil {
		m.FailAndAbort(c, "查询商户失败", err)
		return
	}
	m.Success(c, gin.H{"list": list, "total": total})
}

type merchantSaveRequest struct {
	ID          uint    `json:"id"`
	MC          string  `json:"mc"`
	Title       *string `json:"title"`
	BaseURL     string  `json:"baseUrl"`
	Key         string  `json:"key"`
	GoogleTitle string  `json:"googleTitle"`
	Remark      string  `json:"remark"`
}

func (m MerchantController) Add(c *gin.Context) {
	if !m.allow(c) {
		return
	}
	var req merchantSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		m.FailAndAbort(c, "参数不合法", err)
		return
	}
	row, err := models.CreateMerchant(c, req.MC, req.BaseURL, req.Key, req.Remark, req.Title)
	if err != nil {
		m.FailAndAbort(c, err.Error(), err)
		return
	}
	m.Success(c, row)
}

func (m MerchantController) Edit(c *gin.Context) {
	if !m.allow(c) {
		return
	}
	var req merchantSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.ID == 0 {
		m.FailAndAbort(c, "参数不合法", err)
		return
	}
	row, err := models.UpdateMerchant(c, req.ID, req.MC, req.BaseURL, req.Key, req.GoogleTitle, req.Remark, req.Title)
	if err != nil {
		m.FailAndAbort(c, err.Error(), err)
		return
	}
	m.Success(c, row)
}

func (m MerchantController) BindGoogle(c *gin.Context) {
	if !m.allow(c) {
		return
	}
	var req merchantSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.ID == 0 {
		m.FailAndAbort(c, "参数不合法", err)
		return
	}
	secret, otpauth, row, err := models.BindMerchantGoogle(c, req.ID, req.GoogleTitle)
	if err != nil {
		m.FailAndAbort(c, err.Error(), err)
		return
	}
	m.Success(c, gin.H{
		"merchant": row,
		"secret":   secret,
		"otpauth":  otpauth,
	})
}
