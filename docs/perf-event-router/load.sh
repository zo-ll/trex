#!/bin/sh
# load.sh SECONDS PERIOD: each PERIOD, a new title and a change of an OSC 7501
# status; each 10 periods, an OSC 9 notification. Then it stays quiet.
end=$(( $(date +%s) + $1 ))
i=0
while [ "$(date +%s)" -lt "$end" ]; do
  i=$((i+1))
  printf '\033]0;agent %s\007' "$i"
  if [ $((i%2)) = 0 ]; then
    printf '\033]7501;id=a:state=working\033\\'
  else
    printf '\033]7501;id=a:state=blocked:kind=question\033\\'
  fi
  [ $((i%10)) = 0 ] && printf '\033]9;note %s\033\\' "$i"
  sleep "$2"
done
sleep 100000
