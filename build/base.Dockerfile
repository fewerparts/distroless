FROM scratch
ADD static.tar /
ADD glibc.tar /
ADD openssl-and-compression.tar /
USER 65532:65532
