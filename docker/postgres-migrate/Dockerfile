FROM postgres:15-trixie AS old
FROM postgres:17-trixie

COPY --from=old /usr/lib/postgresql/15/ /usr/lib/postgresql/15/
COPY --from=old /usr/share/postgresql/15/ /usr/share/postgresql/15/
COPY migrate.sh /usr/local/bin/migrate.sh

ENV PGBINOLD=/usr/lib/postgresql/15/bin \
    PGBINNEW=/usr/lib/postgresql/17/bin \
    PGDATAOLD=/var/lib/postgresql/15
ENTRYPOINT ["bash", "/usr/local/bin/migrate.sh"]
