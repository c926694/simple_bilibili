#!/bin/sh
set -eu

escaped_password=$(printf '%s' "$CANAL_MYSQL_PASSWORD" | sed "s/'/''/g")
escaped_database=$(printf '%s' "$MYSQL_DATABASE" | sed 's/`/``/g')
MYSQL_PWD="$MYSQL_ROOT_PASSWORD" mysql --host=mysql --user=root <<SQL
SET SESSION sql_mode = 'NO_BACKSLASH_ESCAPES';
CREATE USER IF NOT EXISTS 'canal'@'%' IDENTIFIED BY '$escaped_password';
ALTER USER 'canal'@'%' IDENTIFIED BY '$escaped_password';
GRANT REPLICATION SLAVE, REPLICATION CLIENT ON *.* TO 'canal'@'%';
GRANT SELECT ON \`${escaped_database}\`.* TO 'canal'@'%';
SQL
