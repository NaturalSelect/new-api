package controller

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestTokenDataMaskingToggleAndOmit(t *testing.T) {
	db := setupTokenControllerTestDB(t)

	token := model.Token{
		UserId:             1,
		Key:                "sk-test-masking-toggle",
		Name:               "masking-test",
		Status:             1,
		UnlimitedQuota:     true,
		DataMaskingEnabled: false,
	}
	require.NoError(t, db.Create(&token).Error)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("id", 1)
		c.Next()
	})
	router.PUT("/api/token/", UpdateToken)

	// 1. Enable explicitly
	body1, _ := json.Marshal(map[string]any{
		"id":                   token.Id,
		"name":                 "masking-test",
		"unlimited_quota":      true,
		"data_masking_enabled": true,
	})
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/token/", bytes.NewReader(body1))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	updated, err := model.GetTokenByIds(token.Id, 1)
	require.NoError(t, err)
	require.True(t, updated.DataMaskingEnabled)

	// 2. Omit field -> keeps true
	body2, _ := json.Marshal(map[string]any{
		"id":              token.Id,
		"name":            "masking-test-renamed",
		"unlimited_quota": true,
	})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/token/", bytes.NewReader(body2))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	updated, err = model.GetTokenByIds(token.Id, 1)
	require.NoError(t, err)
	require.True(t, updated.DataMaskingEnabled)

	// 3. Disable explicitly -> becomes false
	body3, _ := json.Marshal(map[string]any{
		"id":                   token.Id,
		"name":                 "masking-test-renamed",
		"unlimited_quota":      true,
		"data_masking_enabled": false,
	})
	w = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/token/", bytes.NewReader(body3))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	updated, err = model.GetTokenByIds(token.Id, 1)
	require.NoError(t, err)
	require.False(t, updated.DataMaskingEnabled)
}
