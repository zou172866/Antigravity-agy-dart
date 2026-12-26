#ifndef AGY_DART_HOOK_JSON_H
#define AGY_DART_HOOK_JSON_H

#include <stddef.h>

int ascii_eq_ci(const char *a, const char *b);
int is_hex_digit(char c);
void trim_ascii_inplace(char *s);
void skip_ws(const char *s, size_t n, size_t *pos);
int parse_json_string(const char *s, size_t n, size_t *pos, char *out, size_t out_cap);
int skip_json_value(const char *s, size_t n, size_t *pos, int depth);
int is_json_null_at(const char *s, size_t n, size_t pos);

#endif
