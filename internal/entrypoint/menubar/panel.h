typedef struct {
    double x, y, width, height;
} AssRect;

typedef struct {
    AssRect notch, left, right;
    int isVirtual;
} AssNotchLayout;

int ass_quota_panel_prepare(void);
void ass_quota_panel_run(void);
void ass_quota_panel_update(const char *left, const char *right);
void ass_quota_panel_stop(void);
