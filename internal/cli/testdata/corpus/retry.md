# Retry

Retry uses exponential backoff with jitter. Every retry doubles the backoff delay, up to thirty seconds, so a failing dependency is not overwhelmed.
