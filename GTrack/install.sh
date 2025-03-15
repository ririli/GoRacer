#!/usr/bin/env bash
#
# Install GoPV
# GoPV assumes that it has been installed under GOPATH and sets GOPATH accordingly
# GoPV both supports GOPATH and go.mod
# GoPV will be installed under GOPATH/bin/
# cd script directory
CURDIR=/home/lichang/Desktop/goProjects/src/GTrack/GTrack
cd "$CURDIR" || exit 1

# check if under GOPATH
REPATH='/src/GTrack/GTrack'
if [[ "$CURDIR" != *"$REPATH"* ]]
then
  echo "Please make sure the current directory is /SOME/PATH/src/GTrack/GTrack"
  echo "Current directory: $CURDIR"
  exit 1
else
  echo "Step 1: setting GOPATH to install GTrack"
  GOPATH=/home/lichang/Desktop/goProjects
  export GOPATH
  echo "GOPATH is set to $GOPATH"
  echo "Step 2: installing GTrack"
  cd "$CURDIR"/cmd/GTrack || exit 1
  # turn off go mod before installation
  export GO111MODULE=off
  go install
  echo "GTrack is installed in $GOPATH/bin"
fi