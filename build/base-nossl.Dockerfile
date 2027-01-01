FROM scratch
ADD static.tar /
ADD glibc.tar /
USER 65532:65532
