#include "api.h"

int mix(Pixel item) {
    int tmp = tone(item);
    return tmp + tone(item);
}
