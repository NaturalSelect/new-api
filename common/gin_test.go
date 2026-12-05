package common

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newBodyTestContext(body string) *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	return c
}

func TestReplaceRequestBodySwapsCachedBody(t *testing.T) {
	c := newBodyTestContext(`{"old":true}`)
	oldStorage, err := GetBodyStorage(c)
	require.NoError(t, err)

	require.NoError(t, ReplaceRequestBody(c, []byte(`{"new":true,"more":1}`)))

	newStorage, err := GetBodyStorage(c)
	require.NoError(t, err)
	got, err := newStorage.Bytes()
	require.NoError(t, err)
	require.JSONEq(t, `{"new":true,"more":1}`, string(got))

	_, err = oldStorage.Bytes()
	require.ErrorIs(t, err, ErrStorageClosed)

	var decoded struct {
		New bool `json:"new"`
	}
	require.NoError(t, UnmarshalBodyReusable(c, &decoded))
	require.True(t, decoded.New)

	streamed, err := io.ReadAll(c.Request.Body)
	require.NoError(t, err)
	require.JSONEq(t, `{"new":true,"more":1}`, string(streamed))
	require.EqualValues(t, len(`{"new":true,"more":1}`), c.Request.ContentLength)
}

func TestReplaceRequestBodyBeforeBodyWasRead(t *testing.T) {
	c := newBodyTestContext(`{"old":true}`)

	require.NoError(t, ReplaceRequestBody(c, []byte(`{"new":true}`)))

	storage, err := GetBodyStorage(c)
	require.NoError(t, err)
	got, err := storage.Bytes()
	require.NoError(t, err)
	require.JSONEq(t, `{"new":true}`, string(got))
}
