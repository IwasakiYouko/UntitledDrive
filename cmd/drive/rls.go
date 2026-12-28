// SPDX-License-Identifier: AGPL-3.0-only
package main

import _ "embed"

//go:embed migrations/rls_001.sql
var rlsMigration string

func (d *db) rlsSchema() {
	if d.one("select v from storage_revision where v=2") == nil {
		d.rows(rlsMigration)
		d.rows("insert into storage_revision values(2)")
	}
}

// Drop to the non-superuser browse role with a transaction-local visitor
// identity so PostgreSQL enforces RLS on files, versions, shares and links.
func (c *request) restrictBrowse() {
	if c.uid == "" {
		deny()
	}
	c.rows("select set_config('drive.visitor',$1,true)", "user:"+c.uid)
	if c.one("select case when exists(select 1 from pg_roles where rolname='drive_browse') then (exists(select 1 from pg_roles where rolname=current_user and rolsuper) or pg_has_role(current_user,'drive_browse','SET')) else false end ok").b("ok") {
		c.rows("set local role drive_browse")
	}
}
