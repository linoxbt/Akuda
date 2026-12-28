-- Runs once, as the superuser, when a new database is initialised. Clients get a role
-- that owns its database and has no other right. A superuser could run programs on the
-- machine, read the key of the backups and put files into the archive.
\getenv password AKUDA_CLIENT_PASSWORD
-- Postgres must not write the password to its log if this fails.
set log_statement = 'none';
set log_min_error_statement = 'panic';
-- Without the variable this is a syntax error, and the machine stops.
create role app login nosuperuser nocreatedb nocreaterole noreplication nobypassrls password :'password';
create database app owner app;
revoke connect on database postgres from public;
