package handler

import "testing"

func TestAuthFlagsFromValues(t *testing.T) {
	flags := authFlagsFromValues(map[string]string{})
	if flags["email_registration"] != true || flags["phone_registration"] != false {
		t.Fatalf("空配置默认值不符: %+v", flags)
	}
	flags = authFlagsFromValues(map[string]string{
		"captcha_enabled":          "1",
		"captcha_login_enabled":    "1",
		"captcha_register_enabled": "0",
		"login_phone_otp_enabled":  "1",
	})
	if flags["captcha_login"] != true || flags["captcha_register"] != false || flags["phone_otp_login"] != true {
		t.Fatalf("认证开关解析不符: %+v", flags)
	}
}
