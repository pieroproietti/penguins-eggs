#!/usr/bin/env bash
rm ./eggs-setup*
make release
sudo ./dist/eggs-setup-amd64
