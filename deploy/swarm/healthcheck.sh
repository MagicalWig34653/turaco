#!/bin/sh
# Readiness of the API replica (database reachable).
exec wget -q -O /dev/null http://127.0.0.1:8080/health/ready
