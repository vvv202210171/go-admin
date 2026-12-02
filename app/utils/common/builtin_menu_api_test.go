package common

import "testing"

func TestIsBuiltinMenuAPI(t *testing.T) {
	if !IsBuiltinMenuAPI("/api/tinodeUser/list", "GET") {
		t.Fatal("user list should be allowed")
	}
	if !IsBuiltinMenuAPI("/api/tinodeMessage/list", "GET") {
		t.Fatal("message list should be allowed")
	}
	if !IsBuiltinMenuAPI("/api/tinodeMessage/topic/list", "GET") {
		t.Fatal("topic list should be allowed")
	}
	if !IsBuiltinMenuAPI("/api/tinodeUser/summary", "GET") {
		t.Fatal("home summary should be allowed")
	}
	if IsBuiltinMenuAPI("/api/tinodeUser/list", "POST") {
		t.Fatal("non-GET should not match")
	}
	if IsBuiltinMenuAPI("/api/users/list", "GET") {
		t.Fatal("other list APIs should stay under casbin")
	}
	if !IsMerchantAPI("/api/merchant/list") || IsMerchantAPI("/api/users/list") {
		t.Fatal("merchant path check")
	}
	if !IsMerchantAdmin(" Admin ") || !IsMerchantAdmin("t001") || IsMerchantAdmin("t002") {
		t.Fatal("merchant admin check")
	}
	if !IsSelfServiceAPI("/api/sysMenu/getRouters", "GET") {
		t.Fatal("getRouters should be available to any logged-in user")
	}
	if !IsSelfServiceAPI("/api/sysDict/getAllDicts", "GET") {
		t.Fatal("dictionary lookup should be available to any logged-in user")
	}
	if IsSelfServiceAPI("/api/sysMenu/getRouters", "POST") || IsSelfServiceAPI("/api/sysMenu/getMenuList", "GET") {
		t.Fatal("only the login menu query is exempt")
	}
	if IsSelfServiceAPI("/api/sysDict/getAllDicts", "POST") || IsSelfServiceAPI("/api/sysDict/list", "GET") {
		t.Fatal("dictionary management stays under casbin")
	}
}
