#!/bin/sh
# Sends a mix of traffic at the demo gateway so every dashboard panel has data.
K=sk-sy-demo-0000000000000000
U=http://localhost:8080/v1/chat/completions
while true; do
  curl -s -o /dev/null -H "Authorization: Bearer $K" -d '{"model":"smart","messages":[{"role":"user","content":"hi"}]}' $U &
  curl -s -o /dev/null -H "Authorization: Bearer $K" -d '{"model":"bench","temperature":0,"messages":[{"role":"user","content":"cached"}]}' $U &
  curl -s -o /dev/null -H "Authorization: Bearer $K" -d '{"model":"smart","stream":true,"messages":[{"role":"user","content":"stream me"}]}' $U &
  sleep 0.2
done
