package main

import (
	"strings"
	"testing"
)

func TestUserQuotas(t *testing.T) {
	for _, name := range []string{"", "*", "@group", "!alice", "a,b", "-help", "a?", "alice\n", strings.Repeat("x", 256)} {
		if validQuotaUser(name) {
			t.Fatalf("accepted %q", name)
		}
	}
	for _, raw := range []string{"", "<error/>", "<qquota_result>", "<qquota_result><qquota_rule name='bad'/></qquota_result>"} {
		if _, err := parseQuotas([]byte(raw)); err == nil {
			t.Fatal(raw)
		}
	}
	rules, err := parseQuotas([]byte(`<?xml version='1.0'?>
<qquota_result xmlns="http://example.org/qquota.xsd">
 <qquota_rule name="shared/1">
 <queues>all.q</queues><hosts>n1.example.org</hosts>
 <limit resource="slots" limit="5" value="1"/>
 <limit resource="h_vmem" limit="10G" value="1.5G"/>
 </qquota_rule>
 <qquota_rule name="user/1"><users>alice</users><limit resource="gpu" limit="2" value="0"/></qquota_rule>
</qquota_result>`))
	if err != nil || len(rules) != 2 || len(rules[0].Filters) != 2 || rules[0].Filters[1].Kind != "hosts" || rules[0].Filters[1].Value != "n1.example.org" || len(rules[0].Limits) != 2 || rules[0].Limits[1].Used != "1.5G" || rules[1].Limits[0].Used != "0" {
		t.Fatalf("%+v %v", rules, err)
	}
}
