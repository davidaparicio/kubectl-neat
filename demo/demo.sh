#!/usr/bin/env bash
#
# The terminal session shown in the README. To record it again, from this directory,
# with kubectl-neat in the PATH and a test cluster as the current context:
#
#   kubectl apply -f web.yaml && kubectl wait --for=condition=Ready pod/web
#   asciinema rec --overwrite --cols 80 --rows 24 -c ./demo.sh demo.cast
#   agg demo.cast demo.gif

# type a command like a person would, run it, and leave time to read the output
run() {
  local cmd="$1" pause="$2" i
  printf '\e[1;32m$\e[0m '
  sleep 0.6
  for ((i = 0; i < ${#cmd}; i++)); do
    printf '%s' "${cmd:i:1}"
    sleep 0.04
  done
  sleep 0.4
  printf '\n'
  eval "$cmd"
  sleep "$pause"
}

clear
run '# This is the Pod we wrote' 0.3
run 'cat web.yaml' 2.5
run '# This is what Kubernetes gives back' 0.3
run 'kubectl get pod web -o yaml' 2.5
run 'kubectl get pod web -o yaml | wc -l' 2.5
clear
run '# Now with kubectl-neat' 0.3
run 'kubectl neat get pod web' 5
