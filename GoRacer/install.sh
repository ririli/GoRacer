#!/usr/bin/env bash
#
# Install GoPV
# GoPV assumes that it has been installed under GOPATH and sets GOPATH accordingly
# GoPV both supports GOPATH and go.mod
# GoPV will be installed under GOPATH/bin/
# cd script directory
CURDIR=/home/lichang/Desktop/goProjects/src/GoRacer/GoRacer
cd "$CURDIR" || exit 1

# check if under GOPATH
REPATH='/src/GoRacer/GoRacer'
if [[ "$CURDIR" != *"$REPATH"* ]]
then
  echo "Please make sure the current directory is /SOME/PATH/src/GoRacer/GoRacer"
  echo "Current directory: $CURDIR"
  exit 1
else
  echo "Step 1: setting GOPATH to install GoRacer"
  GOPATH=/home/lichang/Desktop/goProjects
  export GOPATH
  echo "GOPATH is set to $GOPATH"
  echo "Step 2: installing GoRacer"
  cd "$CURDIR"/cmd/GoRacer || exit 1
  # turn off go mod before installation
  export GO111MODULE=off
  go install
      # 判断 go install 是否成功
      if [ $? -eq 0 ]; then
          echo "GoRacer is installed in $GOPATH/bin"
      else
          echo "Failed to install GoRacer"
          exit 1
      fi
fi