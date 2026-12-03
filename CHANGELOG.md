# Changelog

## [Unreleased]

### Security

- The ClickHouse admin of each instance now has a password. It is random (32 bytes), made per instance and per
  clone, kept in `admin.secret` in the instance's state directory (mode 0600), and written to `users.xml` only as
  a SHA-256 digest. Instances made by an earlier version get one the next time they are started.
- A branch's login no longer has `CREATE DICTIONARY`. `users.xml`, `logins.json` and the secret are now mode 0600.
- The server refuses outgoing HTTP hosts for URL-type engines, table functions and dictionary sources
  (`remote_url_allow_hosts` is empty).
- `AdminAccess` returns `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` in `Env` for `clickhouse-client`.

**Upgrading:** dictionaries a login created before this release stay in the instance. Check the existing ones
(`SELECT database, name, source FROM system.dictionaries`) and drop any you do not recognise. A dictionary that
uses the admin account stops working once the admin has a password.
