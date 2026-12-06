#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
IMAGE=${PODDY_WORKSPACE_IMAGE:-poddy/workspace-base:sssd-test}
LDAP_IMAGE=${PODDY_LDAP_IMAGE:-osixia/openldap:1.5.0}
LDAP_DOMAIN=${PODDY_LDAP_DOMAIN:-example.com}
LDAP_BASE_DN=${PODDY_LDAP_BASE_DN:-dc=example,dc=com}
LDAP_ADMIN_PASSWORD=${PODDY_LDAP_ADMIN_PASSWORD:-adminpass}
LDAP_USER=${PODDY_LDAP_USER:-ldapuser}
LDAP_PASSWORD=${PODDY_LDAP_USER_PASSWORD:-ldap-pass}
LDAP_UID=${PODDY_LDAP_UID:-2001}
LDAP_GID=${PODDY_LDAP_GID:-2001}
NAME_SUFFIX=$$
NETWORK="poddy-sssd-test-${NAME_SUFFIX}"
LDAP_CONTAINER="poddy-sssd-ldap-${NAME_SUFFIX}"
WORKSPACE_CONTAINER="poddy-sssd-workspace-${NAME_SUFFIX}"
TMP_DIR=$(mktemp -d)
PAM_LOG="${TMP_DIR}/pamtester.log"

cleanup() {
  docker rm -f "$WORKSPACE_CONTAINER" "$LDAP_CONTAINER" >/dev/null 2>&1 || true
  docker network rm "$NETWORK" >/dev/null 2>&1 || true
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

fail() {
  printf 'test-ldap-sssd: %s\n' "$*" >&2
  exit 1
}

command -v docker >/dev/null 2>&1 || fail "docker is required"

if ! docker image inspect "$IMAGE" >/dev/null 2>&1; then
  docker build -f "$ROOT_DIR/docker/workspace/base/Dockerfile" -t "$IMAGE" "$ROOT_DIR"
fi

ssh-keygen -q -t ed25519 -N '' -f "${TMP_DIR}/test-key"
AUTHORIZED_KEY=$(cat "${TMP_DIR}/test-key.pub")

cat >"${TMP_DIR}/sssd.conf" <<EOF
[sssd]
config_file_version = 2
services = nss, pam
domains = poddy

[nss]
filter_groups = root
filter_users = root

[pam]

[domain/poddy]
id_provider = ldap
auth_provider = ldap
access_provider = permit
ldap_uri = ldap://${LDAP_CONTAINER}
ldap_search_base = ${LDAP_BASE_DN}
ldap_schema = rfc2307
ldap_id_use_start_tls = true
ldap_tls_reqcert = never
ldap_default_bind_dn = cn=admin,${LDAP_BASE_DN}
ldap_default_authtok = ${LDAP_ADMIN_PASSWORD}
ldap_user_search_base = ou=people,${LDAP_BASE_DN}
ldap_user_object_class = inetOrgPerson
ldap_user_name = uid
ldap_user_uid_number = uidNumber
ldap_user_gid_number = gidNumber
ldap_group_search_base = ou=groups,${LDAP_BASE_DN}
ldap_group_object_class = posixGroup
ldap_group_name = cn
ldap_group_gid_number = gidNumber
ldap_group_member = memberUid
cache_credentials = true
enumerate = false
EOF

docker network create "$NETWORK" >/dev/null

docker run -d --name "$LDAP_CONTAINER" --network "$NETWORK" \
  -e LDAP_ORGANISATION='Poddy Test' \
  -e "LDAP_DOMAIN=${LDAP_DOMAIN}" \
  -e "LDAP_ADMIN_PASSWORD=${LDAP_ADMIN_PASSWORD}" \
  -e LDAP_TLS=true \
  -e LDAP_TLS_VERIFY_CLIENT=never \
  "$LDAP_IMAGE" >/dev/null

ldap_ready=false
for _ in $(seq 1 60); do
  if docker exec "$LDAP_CONTAINER" ldapsearch -x -H ldap://localhost \
    -b "$LDAP_BASE_DN" -D "cn=admin,${LDAP_BASE_DN}" -w "$LDAP_ADMIN_PASSWORD" \
    -s base >/dev/null 2>&1 \
    && docker exec "$LDAP_CONTAINER" ldapwhoami -x -ZZ -H ldap://localhost \
      -D "cn=admin,${LDAP_BASE_DN}" -w "$LDAP_ADMIN_PASSWORD" >/dev/null 2>&1; then
    ldap_ready=true
    break
  fi
  sleep 1
done
[ "$ldap_ready" = true ] || fail "OpenLDAP did not become ready with STARTTLS"

docker exec -i "$LDAP_CONTAINER" ldapadd -x -H ldap://localhost \
  -D "cn=admin,${LDAP_BASE_DN}" -w "$LDAP_ADMIN_PASSWORD" >/dev/null <<EOF
dn: ou=people,${LDAP_BASE_DN}
objectClass: organizationalUnit
ou: people

dn: ou=groups,${LDAP_BASE_DN}
objectClass: organizationalUnit
ou: groups

dn: uid=${LDAP_USER},ou=people,${LDAP_BASE_DN}
objectClass: inetOrgPerson
objectClass: posixAccount
objectClass: shadowAccount
uid: ${LDAP_USER}
cn: LDAP User
sn: User
givenName: LDAP
displayName: LDAP User
mail: ${LDAP_USER}@${LDAP_DOMAIN}
uidNumber: ${LDAP_UID}
gidNumber: ${LDAP_GID}
homeDirectory: /home/${LDAP_USER}
loginShell: /bin/bash
userPassword: ${LDAP_PASSWORD}

dn: cn=ldapusers,ou=groups,${LDAP_BASE_DN}
objectClass: posixGroup
cn: ldapusers
gidNumber: ${LDAP_GID}
memberUid: ${LDAP_USER}
EOF

docker run -d --name "$WORKSPACE_CONTAINER" --network "$NETWORK" \
  -v "${TMP_DIR}/sssd.conf:/etc/poddy/sssd/sssd.conf:ro" \
  -e "SSH_AUTHORIZED_KEY=${AUTHORIZED_KEY}" \
  --entrypoint /usr/local/bin/poddy-ssh-start \
  "$IMAGE" >/dev/null

for _ in $(seq 1 30); do
  if docker exec "$WORKSPACE_CONTAINER" getent passwd "$LDAP_USER" >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

passwd_entry=$(docker exec "$WORKSPACE_CONTAINER" getent passwd "$LDAP_USER" 2>/dev/null) \
  || fail "getent could not resolve ${LDAP_USER}"
case "$passwd_entry" in
  "${LDAP_USER}:"*":${LDAP_UID}:${LDAP_GID}:"*) ;;
  *) fail "unexpected passwd entry: ${passwd_entry}" ;;
esac

id_output=$(docker exec "$WORKSPACE_CONTAINER" id "$LDAP_USER")
printf '%s\n' "$id_output" | grep -q "uid=${LDAP_UID}(${LDAP_USER})" \
  || fail "id returned an unexpected uid: ${id_output}"
printf '%s\n' "$id_output" | grep -q "gid=${LDAP_GID}(ldapusers)" \
  || fail "id returned an unexpected gid: ${id_output}"

conf_mode=$(docker exec "$WORKSPACE_CONTAINER" stat -c '%a' /etc/sssd/sssd.conf)
[ "$conf_mode" = "600" ] || fail "/etc/sssd/sssd.conf mode is ${conf_mode}, want 600"

docker exec "$WORKSPACE_CONTAINER" test -s /var/log/sssd/sssd.log \
  || fail "SSSD did not write /var/log/sssd/sssd.log"

docker exec "$WORKSPACE_CONTAINER" sh -c \
  'apt-get update -qq && apt-get install -y -qq --no-install-recommends pamtester >/dev/null 2>&1' \
  || fail "could not install pamtester in the test workspace"

if ! printf '%s\n' "$LDAP_PASSWORD" | docker exec -i -u dev "$WORKSPACE_CONTAINER" \
  pamtester su "$LDAP_USER" authenticate >"$PAM_LOG" 2>&1; then
  cat "$PAM_LOG" >&2
  fail "PAM authentication failed for ${LDAP_USER}"
fi

if printf '%s\n' 'definitely-wrong-password' | docker exec -i -u dev "$WORKSPACE_CONTAINER" \
  pamtester su "$LDAP_USER" authenticate >"$PAM_LOG" 2>&1; then
  fail "PAM accepted a wrong password for ${LDAP_USER}"
fi

printf 'test-ldap-sssd: ok (getent, id, PAM auth, config mode)\n'
