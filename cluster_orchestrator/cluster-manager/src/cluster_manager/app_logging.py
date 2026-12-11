import logging
import sys
from logging.handlers import RotatingFileHandler

from .app_config import CONFIG


def configure_logging() -> logging.Logger:
    my_logger = logging.getLogger("cluster_manager")
    if my_logger.handlers:
        return my_logger

    # Get log level from environment variable, default to DEBUG
    log_level_str = CONFIG.log_level.upper() if CONFIG.log_level else "DEBUG"
    log_level = getattr(logging, log_level_str, logging.DEBUG)

    formatter = logging.Formatter("%(asctime)s - %(name)s - %(levelname)s - %(message)s")
    my_logger.setLevel(log_level)

    stdout_handler = logging.StreamHandler(sys.stdout)
    stdout_handler.setLevel(log_level)
    stdout_handler.setFormatter(formatter)
    rotating_handler = RotatingFileHandler("sm.log", maxBytes=1500, backupCount=2, encoding="utf-8")
    rotating_handler.setLevel(log_level)
    rotating_handler.setFormatter(formatter)
    # Dependency logs share the same file handle and rotation lock.
    logging.basicConfig(handlers=[rotating_handler], level=log_level)
    my_logger.propagate = False
    my_logger.addHandler(stdout_handler)
    my_logger.addHandler(rotating_handler)

    return my_logger
