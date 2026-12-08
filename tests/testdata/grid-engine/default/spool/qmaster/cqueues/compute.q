qname compute.q
hostlist node1.example.com @compute
qtype BATCH INTERACTIVE
pe_list threads mpi
h_rt 24:00:00,[node2.example.com=48:00:00]
h_vmem 64G
h_cpu INFINITY
