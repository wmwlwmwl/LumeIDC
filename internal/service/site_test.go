package service

import "testing"

func TestSiteInfoFromValues(t *testing.T) {
	info := SiteInfoFromValues(map[string]string{})
	if info.Name != DefaultSiteName {
		t.Fatalf("空配置应回退默认站点名，got %q", info.Name)
	}
	info = SiteInfoFromValues(map[string]string{
		KeySiteName:        "示例云",
		KeyServiceEmail:    "support@example.com",
		KeyServiceContacts: `[{"type":"qq","name":"QQ","value":"12345"}]`,
	})
	if info.Name != "示例云" || info.ServiceEmail != "support@example.com" {
		t.Fatalf("站点信息未按配置解析: %+v", info)
	}
	// 旧单字段自动补出的 email 在前，显式 contacts 在后（保持既有合并顺序）。
	if len(info.ServiceContacts) != 2 || info.ServiceContacts[0].Type != "email" || info.ServiceContacts[1].Type != "qq" {
		t.Fatalf("联系人合并结果不符: %+v", info.ServiceContacts)
	}
}
