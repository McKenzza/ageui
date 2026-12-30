#!/bin/bash
# Container entrypoint only. The image bounds the whole scenario with timeout.
set -euo pipefail
case "$1:$(hostname)" in
    qmaster:qmaster|execd:execd-0[12]) ;;
    *) exit 1 ;;
esac
[[ -f /.dockerenv && -x /backend.test && $SGE_ROOT == /var/lib/gridengine ]]

# Grid Engine requires matching forward and reverse names on the private network.
for host in qmaster execd-01 execd-02; do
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

cd /tmp
for host in execd-01 execd-02; do
    runuser -u tester -- qsub -terse -h -N "$host" -q "all.q@$host" \
        -o /dev/null -e /dev/null -b y /bin/sleep 12 > "$host.id"
done
runuser -u tester -- qstat -xml -u tester >held.xml
runuser -u tester -- qrls "$(cat execd-01.id)" "$(cat execd-02.id)"
for i in {1..40}; do
    runuser -u tester -- qstat -xml -u tester >running.xml
    if [[ $(grep -c '<state>r</state>' running.xml) == 2 ]]; then break; fi
    sleep 1
done
qstat -f -u tester
grep -q '<state>r</state>' running.xml
ln -s "$SGE_ROOT/default/common/accounting" accounting
until [[ -s accounting && $(grep -c '^all.q:' accounting) == 2 ]]; do sleep 1; done
runuser -u tester -- /backend.test -test.run '^TestGridEngineDocker$' -test.v | tee result.log
grep -q '^--- PASS: TestGridEngineDocker ' result.log
