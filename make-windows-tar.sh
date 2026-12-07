#!/bin/sh
name=$(basename $(go list -m))
os="windows"
arch="amd64"
target="${os}-${arch}"
echo "Creating ${name}-${target}.tar.xz..."

mkdir -p tar/${name}-${target}/bin/
cp bin/${target}/${name}.exe tar/${name}-${target}/bin/
#cp -a system-files/${os}/ tar/${name}-${target}/files
#mv tar/${name}-${target}/files/install.sh tar/${name}-${target}/
#chmod +x tar/${name}-${target}/install.sh
cp README.md "README-${os}.md" LICENSE THIRD_PARTY_NOTICES tar/${name}-${target}/
cp env.example tar/${name}-${target}/
find tar/${name}-${target} -name '.DS_Store' -delete
cd tar
tar --uid 0 --gid 0 --no-acls --no-fflags --no-mac-metadata --no-xattrs --xz -cf ${name}-${target}.tar.xz ${name}-${target}/
rm -r ${name}-${target}/

echo "Done"
