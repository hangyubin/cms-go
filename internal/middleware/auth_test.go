package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

func init() {
	gin.SetMode(gin.TestMode)
	InitJWT("test-jwt-secret")
}

func newAuthContext(header string) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, "/api/admin/test", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	c.Request = req
	return c, w
}

func TestAuthRequired_ValidToken(t *testing.T) {
	token, err := GenerateToken(7, "tester")
	if err != nil {
		t.Fatalf("GenerateToken 失败: %v", err)
	}
	c, _ := newAuthContext("Bearer " + token)

	AuthRequired()(c)

	if c.IsAborted() {
		t.Fatalf("合法 token 不应中断请求")
	}
	if got := c.GetInt("admin_id"); got != 7 {
		t.Fatalf("admin_id 错误: %d", got)
	}
	if got, _ := c.Get("admin_name"); got != "tester" {
		t.Fatalf("admin_name 错误: %v", got)
	}
}

func TestAuthRequired_InvalidCases(t *testing.T) {
	cases := []struct {
		name   string
		header string
	}{
		{name: "缺失 Authorization", header: ""},
		{name: "非法 token", header: "Bearer not-a-token"},
		{name: "缺少 Bearer 前缀", header: "abc.def.ghi"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, w := newAuthContext(tc.header)
			AuthRequired()(c)
			if !c.IsAborted() || w.Code != http.StatusUnauthorized {
				t.Fatalf("应返回 401, aborted=%v code=%d", c.IsAborted(), w.Code)
			}
		})
	}
}

func TestAuthRequired_AlgNoneRejected(t *testing.T) {
	// 构造 alg=none 的未签名 token, 必须被拒绝(防止算法切换攻击)
	claims := jwt.MapClaims{"aid": 9, "name": "hacker", "exp": time.Now().Add(time.Hour).Unix()}
	token, err := jwt.NewWithClaims(jwt.SigningMethodNone, claims).SignedString(jwt.UnsafeAllowNoneSignatureType)
	if err != nil {
		t.Fatalf("生成 none token 失败: %v", err)
	}
	c, w := newAuthContext("Bearer " + token)
	AuthRequired()(c)
	if !c.IsAborted() || w.Code != http.StatusUnauthorized {
		t.Fatalf("alg=none token 应返回 401, aborted=%v code=%d", c.IsAborted(), w.Code)
	}
}

func TestAuthRequired_ExpiredToken(t *testing.T) {
	claims := jwt.MapClaims{
		"aid":  8,
		"name": "expired",
		"exp":  time.Now().Add(-time.Hour).Unix(),
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(jwtSecret)
	if err != nil {
		t.Fatalf("生成过期 token 失败: %v", err)
	}
	c, w := newAuthContext("Bearer " + token)
	AuthRequired()(c)
	if !c.IsAborted() || w.Code != http.StatusUnauthorized {
		t.Fatalf("过期 token 应返回 401, aborted=%v code=%d", c.IsAborted(), w.Code)
	}
}
