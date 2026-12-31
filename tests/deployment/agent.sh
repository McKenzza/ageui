#!/bin/bash
set -eu
for host in qmaster execd-01 execd-02; do
    ip=$(getent ahostsv4 "$host" | awk 'NR==1 {print $1}')
    echo "$ip $host" >> /etc/hosts
done
until [[ -f $SGE_ROOT/default/common/accounting ]] && qstat -f >/dev/null 2>&1; do sleep 1; done
install -d -o tester -m 700 /tmp/tls
install -o tester -m 600 /tls/* /tmp/tls/
exec runuser -u tester -- /ageui-agent --listen=:9443 --agent-id="$(hostname)" --cluster-id=lab \
    --client-name=backend.test --ca=/tmp/tls/ca.crt --cert=/tmp/tls/agent.crt --key=/tmp/tls/agent.key \
    --collector-mode=coordinated --collect-jobs-interval=5s --metric-buffer-dir=/tmp/buffer
