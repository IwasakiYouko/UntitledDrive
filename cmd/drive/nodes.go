// SPDX-License-Identifier: AGPL-3.0-only
package main

import (
	"encoding/hex"
	"strings"
	"unicode"
)

const nodeFields = `id,profile,endpoint,expires,coalesce(node_id,'') "nodeId",coalesce(fingerprint,'') fingerprint,coalesce(pin,'') pin,status,created "createdAt"`

func (c *request) nodes(p []string) any {
	c.super()
	key, op, m := p[1], p[2], c.data
	if key == "" {
		switch c.method {
		case "GET":
			return list(c.rows("select " + nodeFields + " from node_enrollments order by created desc limit 200"))
		case "POST":
			name := m.s("profile")
			prof, ok := profiles[name]
			if !ok || prof.Driver != "node" {
				bad()
			}
			if c.one("select id from node_enrollments where profile=$1 and status in ('pending','approved')", name) != nil {
				conflict()
			}
			c.rows("update node_enrollments set status='revoked',code_hash=null where profile=$1 and status='issued'", name)
			eid, code := id(), id()
			row := require(c.one("insert into node_enrollments(id,profile,endpoint,code_hash,expires,status) values($1,$2,$3,$4,now()+interval '15 minutes','issued') returning "+nodeFields, eid, name, prof.URL, digest(code)))
			row["code"] = code
			return row
		}
		bad()
	}
	if c.method == "DELETE" && op == "" {
		require(c.one("update node_enrollments set status='revoked',code_hash=null where id=$1 and status<>'revoked' returning id", key))
		return nil
	}
	if c.method == "POST" {
		switch op {
		case "approve":
			row := require(c.one("select profile,endpoint from node_enrollments where id=$1 and status='pending' for update", key))
			prof, ok := profiles[row.s("profile")]
			if !ok || prof.Driver != "node" || prof.URL != row.s("endpoint") {
				fail(503, "profile", "节点配置已变更或不可用")
			}
			return require(c.one("update node_enrollments set status='approved' where id=$1 and status='pending' returning "+nodeFields, key))
		case "reject":
			return require(c.one("update node_enrollments set status='rejected',code_hash=null where id=$1 and status in ('issued','pending') returning "+nodeFields, key))
		case "revoke":
			return require(c.one("update node_enrollments set status='revoked',code_hash=null where id=$1 and status<>'revoked' returning "+nodeFields, key))
		}
	}
	bad()
	return nil
}

func (c *request) enrollNode() any {
	if c.method != "POST" || c.path != "/node-enrollment" {
		bad()
	}
	limit("node-enroll", 10)
	m := c.data
	code := m.s("code")
	nodeID := m.s("nodeId")
	fp := strings.ToLower(m.s("fingerprint"))
	pin := m.s("pin")
	if code == "" || !simple.MatchString(nodeID) {
		bad()
	}
	if b, err := hex.DecodeString(fp); err != nil || len(b) != 32 {
		bad()
	}
	if len(pin) > 128 || strings.IndexFunc(pin, unicode.IsControl) >= 0 {
		bad()
	}
	row := c.one("update node_enrollments set node_id=$2,fingerprint=$3,pin=$4,status='pending',code_hash=null where code_hash=$1 and status='issued' and expires>now() returning "+nodeFields, digest(code), nodeID, fp, pin)
	if row == nil {
		deny()
	}
	c.rows("insert into audit(actor,action,target) values('node','node-enroll',$1)", row.s("id"))
	return row
}
