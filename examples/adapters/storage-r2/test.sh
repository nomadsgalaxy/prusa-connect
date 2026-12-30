#!/bin/sh
# Runs the tests against a throwaway S3 server in Docker (Versity Gateway), on loopback only.
port=$((20000 + $$ % 20000)) name=r2-test-$$
docker run -d --rm --name $name --network host -e ROOT_ACCESS_KEY=test-key -e ROOT_SECRET_KEY=test-secret \
	versity/versitygw:latest --port 127.0.0.1:$port --region auto posix /tmp >/dev/null || exit 1
trap 'docker rm -f $name >/dev/null' EXIT
sleep 2
TEST_S3_ENDPOINT=http://127.0.0.1:$port TEST_S3_KEY_ID=test-key TEST_S3_SECRET=test-secret go test -count=1 "$@" .
