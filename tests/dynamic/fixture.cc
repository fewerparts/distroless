extern "C" int puts(const char *);
extern "C" int omp_get_max_threads();
extern "C" char *__cxa_demangle(const char *, char *, __SIZE_TYPE__ *, int *);
extern "C" void free(void *);

int main() {
    try {
        int status = -1;
        char *name = __cxa_demangle("_Z3foov", nullptr, nullptr, &status);
        if (!name || status != 0 || omp_get_max_threads() < 1) {
            return 1;
        }
        free(name);
        throw 65532;
    } catch (int value) {
        if (value != 65532) {
            return 1;
        }
    }
    puts("ok");
    return 0;
}
