# Built from the static binary in bin/, see the Makefile.
FROM postgres:17.12-trixie

# WAL-G's release for glibc 2.39, which runs on Debian 13.
ADD --checksum=sha256:03ead332e08282be8e57dc10762fd2c418ba6a38262f6e3d096252ef45339fd5 \
  https://github.com/wal-g/wal-g/releases/download/v3.0.10/wal-g-pg-24.04-amd64.tar.gz /tmp/wal-g.tar.gz
RUN tar xzf /tmp/wal-g.tar.gz -C /tmp \
  && install -m 755 /tmp/wal-g-pg-24.04-amd64 /usr/local/bin/wal-g \
  && rm /tmp/wal-g* \
  && wal-g --version

COPY images/postgres/akuda.conf /etc/akuda/postgresql.conf
COPY images/postgres/pg_hba.conf /etc/akuda/pg_hba.conf
COPY images/postgres/client.sql /docker-entrypoint-initdb.d/client.sql
COPY images/postgres/entrypoint.sh /usr/local/bin/akuda-entrypoint
COPY images/postgres/verify.sh /usr/local/bin/akuda-verify
COPY bin/akuda-wal /usr/local/bin/akuda-wal
COPY bin/akuda-guest /usr/local/bin/akuda-guest
RUN echo "include '/etc/akuda/postgresql.conf'" >>/usr/share/postgresql/postgresql.conf.sample \
  && install -d -o postgres -g postgres /run/akuda

# A subfolder, because a fresh disk is not empty: it has lost+found.
ENV PGDATA=/var/lib/postgresql/data/pgdata
ENTRYPOINT ["akuda-entrypoint"]
CMD ["postgres"]
