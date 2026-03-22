#!/usr/bin/env bash
#
# Install GoRacer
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

# Before running this script, run install.sh
echo "Make sure you have run install.sh"
#cd testdata/real-Projects/src/github.com

# cd script directory
CURDIR=/home/lichang/Desktop/goProjects/src/GoRacer/GoRacer
cd "$CURDIR" || exit 1

GoRacer=/home/lichang/Desktop/goProjects/bin/GoRacer

# check if GoPV installed
if ! test -f "$GoRacer"; then

  echo "GoRacer is not installed. Run install.sh to install it under $GoRacer"
  exit 1
fi

# turn off go mod before checking
#export GO111MODULE=off

#echo "Step 1: setting GOPATH of the checked grpc"
#export GOPATH=$CURDIR/testdata/goBench
#export GOPATH=$CURDIR/testdata/real-GoProjects
#echo "GOPATH is set to $GOPATH"
#echo ""
#echo "Description of flags of GoRacer:"
#echo "Required Flag: -path=Full path of the application to be checked"
#echo "Required Flag: -include=Relative path (what's after /src/) of the application to be checked"
#echo "Required Flag: -checker=The checkers you want to run, divided by \":\".    Default value:BMOC"
#echo "Optional Flag: -r    Whether all children packages should also be checked recursively"
#echo "Optional Flag: -compile-error    Whether compilation errors should be printed, if there are any"
#echo "Optional Flag: -vendor=Packages that will be ignored, divided by \":\".    Default value:vendor"
#echo ""
#echo "Step 2: running GoPV on a buggy version of grpc in testdata"
#echo "Note: all bugs reported below should be real BMOC bugs"
#echo "GO111MODULE=off $GoRacer -path=$GOPATH/src/google.golang.org/grpc -include=google.golang.org/grpc -checker=BMOC -r"
echo "========================================================================================================================================================"
#GO111MODULE=off $GoPV -path="$GOPATH"/src/goker/blocking -include=goker/blocking -checker=ctx:M_WG:Cond_V -r
#docker still uses GOPATH to manage dependencies
#GO111MODULE=on $GoRacer -mod -mod-abs-path /home/lc/Desktop/goProjects/src/GoRacer/GoRacer/testdata/etcd -mod-module-path /home/lc/Desktop/goProjects/src/GoRacer/GoRacer/testdata/etcd
GO111MODULE=on
# 判断GO111MODULE开关
if [ "$GO111MODULE" = "on" ]; then
    echo "Go module is enabled (GO111MODULE=on)"
else
    echo "Go module is disabled (using GOPATH mode)"
fi
$GoRacer
##gobench
#GoPV -mod -mod-abs-path /home/song2048/桌面/goProject/src/GoPV/GoPV/testdata/gobench/src/goker/blocking -mod-module-path /home/song2048/桌面/goProject/src/GoPV/GoPV/testdata/gobench/src/goker/blocking -r -compile-error -checker=ctx:M_WG:Cond_V
#GoPV -mod -mod-abs-path /home/song2048/桌面/goProject/src/GoPV/GoPV/testdata/real-GoProjects/src/github.com/kubeapps -mod-module-path /home/song2048/桌面/goProject/src/GoPV/GoPV/testdata/real-GoProjects/src/github.com/kubeapps -r -compile-error -checker=ctx:M_WG:Cond_V
