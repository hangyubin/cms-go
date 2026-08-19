package model

import (
	"crypto/md5"
	"encoding/hex"
)

// TableName 返回 mac_ 前缀表名
func TableName(name string) string {
	return "mac_" + name
}

// MD5 计算 md5 值
func MD5(s string) string {
	h := md5.Sum([]byte(s))
	return hex.EncodeToString(h[:])
}
