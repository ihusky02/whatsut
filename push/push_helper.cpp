#include <cstdio>

int main(int argc, char *argv[])
{
    if (argc < 3) {
        return 1;
    }

    FILE *in = std::fopen(argv[1], "rb");
    if (!in) {
        return 2;
    }

    FILE *out = std::fopen(argv[2], "wb");
    if (!out) {
        std::fclose(in);
        return 3;
    }

    char buf[4096];
    size_t n = 0;
    while ((n = std::fread(buf, 1, sizeof(buf), in)) > 0) {
        if (std::fwrite(buf, 1, n, out) != n) {
            std::fclose(in);
            std::fclose(out);
            return 4;
        }
    }

    std::fclose(in);
    std::fclose(out);
    return 0;
}
