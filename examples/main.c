#include <signal.h>
#include <stdio.h>
#include <unistd.h>
static volatile sig_atomic_t running = 1;
static void stop(int signal_number) { (void)signal_number; running = 0; }
int main(void) {
    signal(SIGTERM, stop);
    signal(SIGINT, stop);
    puts("Gitea Builder example started");
    fflush(stdout);
    while (running) sleep(1);
    return 0;
}
