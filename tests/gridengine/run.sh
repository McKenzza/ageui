#!/bin/bash
# Container entrypoint only. The image bounds the whole scenario with timeout.
set -euo pipefail
case "$1:$(hostname)" in
    qmaster:qmaster|execd:execd-0[12]) ;;
    *) exit 1 ;;
esac
[[ -f /.dockerenv && -x /backend.test && $SGE_ROOT == /var/lib/gridengine ]]

# Grid Engine requires matching forward and reverse names on the private network.
hosts=(qmaster execd-01 execd-02)
if [[ ${AGEUI_DEPLOYMENT_TEST:-} == 1 ]]; then hosts+=(agent-a agent-b); fi
for host in "${hosts[@]}"; do
    until ip=$(getent ahostsv4 "$host" | awk 'NR==1 {print $1}') && [[ -n $ip ]]; do
        sleep 1
    done
    echo "$ip $host" >> /etc/hosts
done
echo qmaster > "$SGE_ROOT/default/common/act_qmaster"

if [[ $1 == execd ]]; then
    until qstat -f 2>/dev/null | grep -Fq "all.q@$(hostname)"; do sleep 1; done
    SGE_ND=1 exec sge_execd
fi

sge_qmaster
until qconf -sh >/dev/null 2>&1; do sleep 1; done
qconf -as qmaster
for host in execd-01 execd-02; do
    qconf -as "$host"
    # Omit read-only fields from the Debian execution host template.
    qconf -se template | sed -e '/^load_values/d' -e '/^processors/d' \
        -e "s/^hostname .*/hostname $host/" >/tmp/host
    qconf -Ae /tmp/host
done
qconf -sq | sed -e 's/^qname .*/qname all.q/' \
    -e 's/^hostlist .*/hostlist execd-01 execd-02/' \
    -e 's|^shell .*|shell /bin/bash|' -e 's/^pe_list .*/pe_list NONE/' \
    -e 's/^load_thresholds .*/load_thresholds NONE/' >/tmp/queue
qconf -Aq /tmp/queue
until qstat -f | awk '/0\/0\/1.*lx-/ {n++} END {exit n!=2}'; do sleep 1; done

if [[ ${AGEUI_DEPLOYMENT_TEST:-} == 1 ]]; then
    for host in agent-a agent-b; do qconf -as "$host"; qconf -ah "$host"; done
    touch "$SGE_ROOT/default/common/accounting"
    chown sgeadmin "$SGE_ROOT/default/common/accounting"
    touch /tmp/cluster-ready
    exec sleep infinity
fi

cd /tmp
for host in execd-01 execd-02; do
    runuser -u tester -- qsub -terse -h -N "$host" -q "all.q@$host" \
        -o /dev/null -e /dev/null -b y /bin/sleep 12 > "$host.id"
done
# Keys exist only in this disposable container. Both processes run as tester.
install -d -o tester -m 700 /tmp/agent
cd /tmp/agent
runuser -u tester -- bash -eu <<'CERTS'
openssl req -x509 -newkey ed25519 -nodes -days 1 -subj /CN=test-ca -keyout ca.key -out ca.pem
for name in server client; do
    openssl req -new -newkey ed25519 -nodes -subj "/CN=$name" -keyout "$name.key" -out "$name.csr"
    if [[ $name == server ]]; then
        printf 'subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\n' > extensions
    else
        printf 'subjectAltName=DNS:backend.test\nextendedKeyUsage=clientAuth\n' > extensions
    fi
    openssl x509 -req -in "$name.csr" -CA ca.pem -CAkey ca.key -CAcreateserial -days 1 -extfile extensions -out "$name.pem"
done
CERTS
runuser -u tester -- /ageui-agent --collector-mode=active --prometheus-enable --client-name backend.test --allow-writes jobs \
    --ca ca.pem --cert server.pem --key server.key &
until openssl s_client -connect 127.0.0.1:9443 -cert client.pem -key client.key \
    -CAfile ca.pem -verify_return_error </dev/null >/dev/null 2>&1; do sleep 1; done
runuser -u tester -- /backend.test -test.run '^TestGridEngineDocker$' -test.v | tee result.log
grep -q '^--- PASS: TestGridEngineDocker ' result.log
