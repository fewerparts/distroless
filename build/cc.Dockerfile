FROM scratch
ADD static.tar /
ADD glibc.tar /
ADD openssl-and-compression.tar /
ADD cc.tar /
USER 65532:65532
