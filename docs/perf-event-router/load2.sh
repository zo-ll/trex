#!/bin/sh
# load2.sh SECONDS PERIOD MODE: like load.sh, but only titles (MODE=title),
# only status changes (MODE=status), or only bells (MODE=bell).
end=$(( $(date +%s) + $1 ))
i=0
while [ "$(date +%s)" -lt "$end" ]; do
  i=$((i+1))
  case $3 in
  title) printf '\033]0;agent %s\007' "$i" ;;
  status) if [ $((i%2)) = 0 ]; then printf '\033]7501;id=a:state=working\033\\'; else printf '\033]7501;id=a:state=blocked:kind=question\033\\'; fi ;;
  working) printf '\033]7501;id=a:state=working\033\\' ;;
  esac
  sleep "$2"
done
sleep 100000
