#include "hook_json.h"
#include <ctype.h>
#include <string.h>

int ascii_eq_ci(const char *a, const char *b) {
    while (*a && *b) {
        if (tolower((unsigned char)*a) != tolower((unsigned char)*b)) {
            return 0;
        }
        a++;
        b++;
    }
    return *a == '\0' && *b == '\0';
}

int is_hex_digit(char c) {
    return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
}

void trim_ascii_inplace(char *s) {
    if (!s || s[0] == '\0') {
        return;
    }
    size_t len = strlen(s);
    size_t start = 0;
    while (start < len && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r' || s[start] == '\n')) {
        start++;
    }
    size_t end = len;
    while (end > start && (s[end - 1] == ' ' || s[end - 1] == '\t' || s[end - 1] == '\r' || s[end - 1] == '\n')) {
        end--;
    }
    size_t new_len = end - start;
    if (start > 0 && new_len > 0) {
        memmove(s, s + start, new_len);
    }
    s[new_len] = '\0';
}

void skip_ws(const char *s, size_t n, size_t *pos) {
    while (*pos < n) {
        unsigned char c = (unsigned char)s[*pos];
        if (c == ' ' || c == '\t' || c == '\r' || c == '\n') {
            (*pos)++;
        } else {
            break;
        }
    }
}

/* Parse a JSON string starting at s[*pos] == '"'. Writes decoded bytes into out
 * (if out != NULL). Returns 1 on valid string, 0 on malformed/unterminated/overflow. */
int parse_json_string(const char *s, size_t n, size_t *pos, char *out, size_t out_cap) {
    if (*pos >= n || s[*pos] != '"') {
        return 0;
    }
    (*pos)++;
    size_t o = 0;
    while (*pos < n) {
        char c = s[(*pos)++];
        if (c == '"') {
            if (out && out_cap > 0) {
                out[o] = '\0';
            }
            return 1;
        }
        if (c == '\\') {
            if (*pos >= n) {
                return 0;
            }
            char esc = s[(*pos)++];
            char decoded = esc;
            switch (esc) {
                case '"':  decoded = '"';  break;
                case '\\': decoded = '\\'; break;
                case '/':  decoded = '/';  break;
                case 'b':  decoded = '\b'; break;
                case 'f':  decoded = '\f'; break;
                case 'n':  decoded = '\n'; break;
                case 'r':  decoded = '\r'; break;
                case 't':  decoded = '\t'; break;
                case 'u':
                    /* Conservatively fall back to Go if \uXXXX appears in a captured string. */
                    if (*pos + 4 > n ||
                        !is_hex_digit(s[*pos]) || !is_hex_digit(s[*pos + 1]) ||
                        !is_hex_digit(s[*pos + 2]) || !is_hex_digit(s[*pos + 3])) {
                        return 0;
                    }
                    if (out != NULL) {
                        return 0;
                    }
                    *pos += 4;
                    continue;
                default:
                    return 0;
            }
            if (out != NULL) {
                if (o + 1 >= out_cap) {
                    return 0;
                }
                out[o++] = decoded;
            }
            continue;
        }
        if ((unsigned char)c < 0x20) {
            return 0;
        }
        if (out != NULL) {
            if (o + 1 >= out_cap) {
                return 0;
            }
            out[o++] = c;
        }
    }
    return 0;
}

/* Skip any valid JSON value at s[*pos]. Returns 1 on success, 0 on syntax error. */
int skip_json_value(const char *s, size_t n, size_t *pos, int depth) {
    if (depth > 64) {
        return 0;
    }
    skip_ws(s, n, pos);
    if (*pos >= n) {
        return 0;
    }
    char c = s[*pos];
    if (c == '"') {
        return parse_json_string(s, n, pos, NULL, 0);
    }
    if (c == '{') {
        (*pos)++;
        skip_ws(s, n, pos);
        if (*pos < n && s[*pos] == '}') {
            (*pos)++;
            return 1;
        }
        for (;;) {
            skip_ws(s, n, pos);
            if (!parse_json_string(s, n, pos, NULL, 0)) {
                return 0;
            }
            skip_ws(s, n, pos);
            if (*pos >= n || s[*pos] != ':') {
                return 0;
            }
            (*pos)++;
            if (!skip_json_value(s, n, pos, depth + 1)) {
                return 0;
            }
            skip_ws(s, n, pos);
            if (*pos >= n) {
                return 0;
            }
            if (s[*pos] == ',') {
                (*pos)++;
                continue;
            }
            if (s[*pos] == '}') {
                (*pos)++;
                return 1;
            }
            return 0;
        }
    }
    if (c == '[') {
        (*pos)++;
        skip_ws(s, n, pos);
        if (*pos < n && s[*pos] == ']') {
            (*pos)++;
            return 1;
        }
        for (;;) {
            if (!skip_json_value(s, n, pos, depth + 1)) {
                return 0;
            }
            skip_ws(s, n, pos);
            if (*pos >= n) {
                return 0;
            }
            if (s[*pos] == ',') {
                (*pos)++;
                continue;
            }
            if (s[*pos] == ']') {
                (*pos)++;
                return 1;
            }
            return 0;
        }
    }
    if (c == 't' && *pos + 4 <= n && memcmp(s + *pos, "true", 4) == 0) {
        *pos += 4;
        return 1;
    }
    if (c == 'f' && *pos + 5 <= n && memcmp(s + *pos, "false", 5) == 0) {
        *pos += 5;
        return 1;
    }
    if (c == 'n' && *pos + 4 <= n && memcmp(s + *pos, "null", 4) == 0) {
        *pos += 4;
        return 1;
    }
    if (c == '-' || (c >= '0' && c <= '9')) {
        if (c == '-') {
            (*pos)++;
        }
        if (*pos >= n || s[*pos] < '0' || s[*pos] > '9') {
            return 0;
        }
        while (*pos < n && s[*pos] >= '0' && s[*pos] <= '9') {
            (*pos)++;
        }
        if (*pos < n && s[*pos] == '.') {
            (*pos)++;
            if (*pos >= n || s[*pos] < '0' || s[*pos] > '9') {
                return 0;
            }
            while (*pos < n && s[*pos] >= '0' && s[*pos] <= '9') {
                (*pos)++;
            }
        }
        if (*pos < n && (s[*pos] == 'e' || s[*pos] == 'E')) {
            (*pos)++;
            if (*pos < n && (s[*pos] == '+' || s[*pos] == '-')) {
                (*pos)++;
            }
            if (*pos >= n || s[*pos] < '0' || s[*pos] > '9') {
                return 0;
            }
            while (*pos < n && s[*pos] >= '0' && s[*pos] <= '9') {
                (*pos)++;
            }
        }
        return 1;
    }
    return 0;
}

int is_json_null_at(const char *s, size_t n, size_t pos) {
    return pos + 4 <= n && memcmp(s + pos, "null", 4) == 0;
}

