package git

import (
	"net/url"
	"reflect"
	"testing"
)

func TestSystemProxy(t *testing.T) {
	mac := parseScutil(`<dictionary> {
  ExceptionsList : <array> {
    0 : *.local
    1 : 169.254/16
  }
  HTTPEnable : 0
  HTTPSEnable : 1
  HTTPSPort : 8080
  HTTPSProxy : proxy.corp
  ProxyAutoConfigEnable : 1
  ProxyAutoConfigURLString : http://wpad/proxy.pac
}
`)
	want := SystemProxy{HTTPS: "proxy.corp:8080", Bypass: []string{"*.local", "169.254/16"}, PAC: "http://wpad/proxy.pac"}
	if !reflect.DeepEqual(mac, want) {
		t.Errorf("scutil: %+v", mac)
	}
	all := parseWinINET(true, "10.0.0.1:3128", "<local>;*.corp.example;10.*", "")
	split := parseWinINET(true, "http=a:1;https=b:2;ftp=c:3", "", "")
	if all.HTTP != "10.0.0.1:3128" || all.HTTPS != all.HTTP || split.HTTP != "a:1" || split.HTTPS != "b:2" {
		t.Errorf("WinINET: %+v %+v", all, split)
	}
	if off := parseWinINET(false, "a:1", "", "http://pac"); off.HTTPS != "" || off.PAC != "http://pac" {
		t.Errorf("disabled: %+v", off)
	}
	for host, direct := range map[string]bool{
		"github.com": false, "build": true, "git.corp.example": true, "10.1.2.3": true, "127.0.0.1": true, "localhost": true,
	} {
		got, err := systemProxyFor(all, &url.URL{Scheme: "https", Host: host})
		if err != nil || (got == nil) != direct || got != nil && got.String() != "http://10.0.0.1:3128" {
			t.Errorf("%s: %v %v", host, got, err)
		}
	}
	if !bypassed(mac.Bypass, "169.254.3.4") || bypassed(mac.Bypass, "github.com") {
		t.Error("CIDR bypass")
	}
	for address, masked := range map[string]string{
		"http://bob:s3cret@proxy:8080": "http://bob:***@proxy:8080",
		"bob:s3cret@proxy:8080":        "***@proxy:8080",
		"http://proxy:8080":            "http://proxy:8080",
	} {
		if got := MaskProxy(address); got != masked {
			t.Errorf("MaskProxy(%q) = %q", address, got)
		}
	}
}
