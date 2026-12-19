# The LDAP fixture's image: glauth with this fixture's directory baked in, and
# a certificate made at build time, so no private key is kept in the tree.
#
# An image of its own rather than a mounted file, for the reason
# docker/mosquitto-fixture/Dockerfile gives: no bind mounts.
FROM alpine:3.22@sha256:49340b346798875b5592e5d420241f2f9cfba5f47e62ebb1446a1b34734e898f AS certificate

RUN apk add --no-cache openssl \
 && openssl req -x509 -newkey rsa:2048 -nodes -days 3650 -subj "/CN=localhost" \
      -addext "subjectAltName=DNS:localhost,DNS:ldap-fixture,IP:127.0.0.1" \
      -keyout /fixture.key -out /fixture.crt \
 && chmod 0444 /fixture.key /fixture.crt

FROM glauth/glauth:v2.4.0@sha256:b3efd79fc32ac626ad1b18e36ab42fac2e2ac662454582fdfa21cc82efab786b

COPY config/glauth.cfg /app/config/config.cfg
COPY --from=certificate /fixture.crt /fixture.key /app/config/
