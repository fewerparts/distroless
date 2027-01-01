#include <dlfcn.h>
#include <netdb.h>
#include <pwd.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static void require(int ok, const char *what) {
    if (!ok) {
        fprintf(stderr, "failed: %s\n", what);
        exit(1);
    }
}

static void *library(const char *name, int expected) {
    void *handle = dlopen(name, RTLD_LOCAL | RTLD_NOW);
    require((handle != NULL) == expected, name);
    return handle;
}

static void *symbol(void *handle, const char *name) {
    void *address = dlsym(handle, name);
    require(address != NULL, name);
    return address;
}

static void openssl(void *ssl, void *crypto) {
    unsigned long (*version)(void) = symbol(crypto, "OpenSSL_version_num");
    const void *(*method)(void) = symbol(ssl, "TLS_client_method");
    void *(*create)(const void *) = symbol(ssl, "SSL_CTX_new");
    void (*destroy)(void *) = symbol(ssl, "SSL_CTX_free");
    int (*trust)(void *) = symbol(ssl, "SSL_CTX_set_default_verify_paths");
    void *(*store)(const void *) = symbol(ssl, "SSL_CTX_get_cert_store");
    void *(*objects)(const void *) = symbol(crypto, "X509_STORE_get0_objects");
    int (*count)(const void *) = symbol(crypto, "OPENSSL_sk_num");
    require((version() >> 28) == 3, "OpenSSL 3");
    void *ctx = create(method());
    require(ctx != NULL, "TLS client context");
    require(trust(ctx) == 1 && count(objects(store(ctx))) > 0, "default OpenSSL trust store");
    destroy(ctx);
}

int main(int argc, char **argv) {
    require(argc == 2, "image name");
    int tls = strcmp(argv[1], "base-nossl") != 0;
    int cc = strcmp(argv[1], "cc") == 0;
    require(getuid() == 65532 && getgid() == 65532, "nonroot identity");
    struct passwd *account = getpwuid(getuid());
    require(account && !strcmp(account->pw_name, "nonroot"), "glibc account lookup");
    struct addrinfo *addresses = NULL;
    require(getaddrinfo("localhost", "https", NULL, &addresses) == 0 && addresses, "glibc host and service lookup");
    freeaddrinfo(addresses);
    library("libm.so.6", 1);
    library("libnss_files.so.2", 1);
    library("libnss_dns.so.2", 1);
    library("libresolv.so.2", 1);
    void *ssl = library("libssl.so.3", tls);
    void *crypto = library("libcrypto.so.3", tls);
    void *zstd = library("libzstd.so.1", tls);
    void *zlib = library("libz.so.1", tls);
    if (tls) {
        openssl(ssl, crypto);
        unsigned (*zstd_version)(void) = symbol(zstd, "ZSTD_versionNumber");
        const char *(*zlib_version)(void) = symbol(zlib, "zlibVersion");
        require(zstd_version() >= 10505 && zlib_version()[0] == '1', "compression libraries");
    }
    library("libstdc++.so.6", cc);
    library("libgomp.so.1", cc);
    library("libgcc_s.so.1", cc);
    puts("ok");
    return 0;
}
